package desktop

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/gofrs/flock"
	"github.com/lxqy1234/laicai-cli/internal/bi"
)

const (
	overviewTTL      = 5 * time.Minute
	maxOverviewBytes = 256 << 10
)

var accessVersionPattern = regexp.MustCompile("^v1[.][A-Za-z0-9_-]{22}$")

// The receipt is transport metadata, not part of public schema or query output.
type catalogReply struct {
	bi.Catalog
	AccessVersion string
}

// A positive preflight hint, never a grant. Do not persist the full directory,
// role, account, request, device information or any business results.
type overviewHint struct {
	Version string
	Until   time.Time
	Params  []string
	Stores  []string
}

func (g gateway) clearOverview() {
	path := g.overviewFile
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
		_ = os.Remove(path)
	}
}

// A different login, environment or BI origin cannot reuse this file. The key
// exists only while a vault credential is available; never store it on disk.
func (g gateway) overviewCipher(c *credential) (cipher.AEAD, error) {
	key, err := hkdf.Key(sha256.New, []byte(c.Token), []byte(c.GrantID), "laicai-cli/overview/v1/"+g.base, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// A preflight is optional. Leave foreign directories, pipes and symlinks
// untouched, including at the lock path, and ask BI directly instead.
func regularOrAbsent(path string) bool {
	info, err := os.Lstat(path)
	return os.IsNotExist(err) || (err == nil && info.Mode().IsRegular())
}

func (g gateway) saveOverview(c *credential, v catalogReply, now time.Time) {
	data, err := v.Lookup(bi.Realtime)
	if err != nil || v.AccessVersion == "" || len(v.Scope.AllowedStoreIDs) == 0 || len(data.AllowedParams) == 0 {
		g.clearOverview()
		return
	}
	until := now.Add(overviewTTL)
	if c.ExpiresAt.Before(until) {
		until = c.ExpiresAt
	}
	hint := overviewHint{Version: v.AccessVersion, Until: until, Params: data.AllowedParams, Stores: v.Scope.AllowedStoreIDs}
	raw, err := json.Marshal(hint)
	if err != nil || len(raw) > maxOverviewBytes {
		return
	}
	aead, err := g.overviewCipher(c)
	if err != nil {
		return
	}
	sealed := aead.Seal(nil, nil, raw, nil)
	path := g.overviewFile
	if path == "" || len(sealed) > maxOverviewBytes || os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return
	}
	if !regularOrAbsent(path) {
		return
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".overview-*")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	_, err = f.Write(sealed)
	if closeErr := f.Close(); err == nil && closeErr == nil {
		_ = os.Rename(f.Name(), path)
	}
}

func (g gateway) loadOverview(c *credential, now time.Time) (catalogReply, bool) {
	path := g.overviewFile
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxOverviewBytes {
		return catalogReply{}, false
	}
	f, err := os.Open(path)
	if err != nil {
		return catalogReply{}, false
	}
	defer f.Close()
	sealed, err := io.ReadAll(io.LimitReader(f, maxOverviewBytes+1))
	if err != nil || len(sealed) > maxOverviewBytes {
		return catalogReply{}, false
	}
	aead, err := g.overviewCipher(c)
	if err != nil {
		return catalogReply{}, false
	}
	raw, err := aead.Open(nil, nil, sealed, nil)
	var hint overviewHint
	if err != nil || json.Unmarshal(raw, &hint) != nil || !accessVersionPattern.MatchString(hint.Version) ||
		!now.Before(hint.Until) || hint.Until.After(now.Add(overviewTTL)) || hint.Until.After(c.ExpiresAt) ||
		len(hint.Params) == 0 || len(hint.Stores) == 0 {
		return catalogReply{}, false
	}
	return catalogReply{AccessVersion: hint.Version, Catalog: bi.Catalog{
		OK: true, SchemaVersion: "1.0",
		Datasets: []bi.Dataset{{Dataset: bi.Realtime, AllowedParams: hint.Params}},
		Scope:    bi.Scope{AllowedStoreIDs: hint.Stores, StoreCount: len(hint.Stores)},
	}}, true
}

// A local rejection must not hide newly granted access. When reconciling a
// result, only a receipt matching that response can avoid a fresh preflight.
func (g gateway) overviewCatalog(ctx context.Context, c *credential, r bi.Request, required *string) (catalogReply, error) {
	reuse := func() (catalogReply, bool) {
		v, hit := g.loadOverview(c, time.Now())
		if !hit || (required != nil && v.AccessVersion != *required) {
			return catalogReply{}, false
		}
		_, err := v.CheckOverview(r)
		return v, err == nil
	}
	if v, ok := reuse(); ok {
		return v, nil
	}
	// Share only a successful directory fill, never results. A missing or
	// unwritable cache can be bypassed, but a busy writer cannot: releasing
	// every waiter to BI on timeout multiplies an already slow preflight.
	lockPath := g.overviewFile + ".lock"
	if g.overviewFile != "" && regularOrAbsent(lockPath) {
		lock := flock.New(lockPath)
		wait, cancel := context.WithTimeout(ctx, maxReadWait)
		locked, err := lock.TryLockContext(wait, 10*time.Millisecond)
		cancel()
		if err == context.Canceled || err == context.DeadlineExceeded {
			failure := readWaitError(ctx)
			failure.Recovery.Stage = "schema"
			if required != nil {
				failure.Message = "原查询已发送，但未能完成权限目录复核，未使用本次结果。"
			} else if ctx.Err() == nil {
				failure.Message = "等待本机目录校验超时，未发出新请求。请稍后再查。"
			}
			return catalogReply{}, failure
		}
		if locked {
			defer lock.Unlock()
			if v, ok := reuse(); ok {
				return v, nil
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return catalogReply{}, networkProblem(err)
	}
	now := time.Now()
	if !now.Before(c.ExpiresAt) {
		return catalogReply{}, newProblem(3, "SHARE_EXPIRED", "个人凭证已到期，请运行 laicai-cli auth login。")
	}
	if failure := pausedRead(time.Now); failure != nil {
		return catalogReply{}, failure
	}
	v, err := g.readCatalog(ctx, c, true)
	if err != nil {
		return catalogReply{}, err
	}
	_, err = v.CheckOverview(r)
	return v, err
}
