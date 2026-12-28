package desktop

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/flock"
	"github.com/zalando/go-keyring"
)

const (
	current = "current"
	pending = "pending"
)

type credential struct {
	// Only a signed post-consent delivery can opt this grant into device auditing.
	DeviceAudit string    `json:"deviceAudit,omitempty"`
	DeviceKey   string    `json:"deviceKey,omitempty"`
	GrantID     string    `json:"grantId"`
	Account     string    `json:"account"`
	ExpiresAt   time.Time `json:"expiresAt"`
	Gateway     string    `json:"gatewayKey,omitempty"`
	Token       string    `json:"token"`
	Activation  string    `json:"activation,omitempty"`
	Verified    time.Time `json:"verifiedAt"`
}

var (
	validID      = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$`)
	validToken   = regexp.MustCompile(`^[a-f0-9]{64}$`)
	validProof   = regexp.MustCompile(`^[a-zA-Z0-9_-]{43}$`)
	validGateway = regexp.MustCompile(`^[!-~]{16,}$`)
)

func (c *credential) valid(slot string) bool {
	return validID.MatchString(c.GrantID) && !c.ExpiresAt.IsZero() && c.Account != "" &&
		len(c.Gateway) <= 1024 && validGateway.MatchString(c.Gateway) && validToken.MatchString(c.Token) &&
		((slot == current && c.Activation == "") || (slot == pending && validProof.MatchString(c.Activation)))
}

type vault interface {
	load(slot string) (*credential, error)
	save(slot string, c *credential) error
	remove(slot string) error
}

// A command chooses its backend once, on first use. Neither an outage between
// reads nor a retry during promotion can move a credential to a different store.
type systemVault struct {
	choose func() (vaultBackend, error)
}

type vaultBackend struct {
	open      func() (vaultItems, error)
	temporary bool
	byteLimit int
}

type vaultItems interface {
	get(slot string) (string, error)
	set(slot, raw string, expires time.Time) error
	remove(slot string) error
	close()
}

const (
	sessionTTL       = 15 * time.Minute
	windowsBlobLimit = 5 * 512
)

var (
	keyringMissing     = newProblem(1, "KEYRING_MISSING", "当前系统会话没有可用的凭据库，请使用本人交互式登录并启用系统凭据服务。")
	keyringLocked      = newProblem(1, "KEYRING_LOCKED", "系统凭据库已锁定或访问被拒绝，请在系统中解锁并允许访问后重试。")
	keyringTimeout     = newProblem(1, "KEYRING_TIMEOUT", "系统凭据库响应超时，请检查当前登录会话及凭据服务后重试。")
	keyringCapacity    = newProblem(1, "KEYRING_TOO_LARGE", "授权内容超过系统凭据库的单项容量，请联系管理员，勿手动复制密钥。")
	sessionUnavailable = newProblem(1, "SESSION_UNAVAILABLE", "当前环境没有可用的 Secret Service，也无法建立受保护的临时会话。请改用支持安全存储的个人终端或经营 BI 网页。")
)

// Only test binaries call MockKeyring. The production CLI has no flag or
// environment variable for substituting a credential store.
var newVault = func() vault { return scopedVault(service) }

func MockKeyring() {
	keyring.MockInit()
	newVault = func() vault { return systemVault{} }
}

func scopedVault(namespace string) systemVault {
	return systemVault{choose: sync.OnceValues(func() (vaultBackend, error) {
		return platformBackend(namespace)
	})}
}

func (v systemVault) backend() (vaultBackend, error) {
	if v.choose == nil {
		return nativeBackend(service), nil
	}
	return v.choose()
}

func temporaryVault(v vault) bool {
	s, ok := v.(systemVault)
	if !ok {
		return false
	}
	b, err := s.backend()
	return err == nil && b.temporary
}

// A successful search does not prove that the kernel permits adding keys,
// setting an expiry and reading them from the user keyring. Check all of those
// with a disposable marker before requesting a new personal grant.
func prepareVault(v vault, replace bool) error {
	s, ok := v.(systemVault)
	if !ok {
		return nil
	}
	b, err := s.backend()
	if err != nil || !b.temporary {
		return err
	}
	store, err := b.open()
	if err != nil {
		return err
	}
	defer store.close()
	if local, ok := store.(interface{ preflight(bool) error }); ok {
		return local.preflight(replace)
	}
	name := "probe." + rand.Text()
	err = writeVerified(store, name, rand.Text(), time.Now().Add(30*time.Second))
	if e := store.remove(name); err != nil || e != nil {
		return sessionUnavailable
	}
	// Login owns the session lock. Passive reads never remove a slot that
	// might have been concurrently replaced by another command.
	for _, slot := range []string{pending, current} {
		saved, err := readCredential(store, slot, true)
		if err != nil {
			return err
		}
		if saved == nil {
			if err := removePair(store, slot); err != nil {
				return err
			}
		}
	}
	return nil
}

func vaultError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, keyring.ErrSetDataTooBig):
		return keyringCapacity
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded):
		return keyringTimeout
	case errors.Is(err, os.ErrPermission):
		return keyringLocked
	}
	// Only return errors authored by the application. Never forward native
	// errors (which can contain account names, D-Bus details or file paths).
	switch err {
	case keyringLocked, keyringMissing, keyringTimeout, keyringCapacity, sessionUnavailable, sessionRestart:
		return err
	}
	return platformVaultError(err)
}

type nativeItems struct{ name string }

func nativeBackend(namespace string) vaultBackend {
	return vaultBackend{open: func() (vaultItems, error) { return nativeItems{namespace}, nil }}
}

func (s nativeItems) get(slot string) (string, error)         { return keyring.Get(s.name, slot) }
func (s nativeItems) set(slot, raw string, _ time.Time) error { return keyring.Set(s.name, slot, raw) }
func (s nativeItems) remove(slot string) error                { return keyring.Delete(s.name, slot) }
func (s nativeItems) close()                                  {}

// Keep the application-wide gateway key separate from the personal token.
// GrantID binds the two items; an interrupted write cannot mix two accounts.
type gatewayItem struct {
	GrantID string `json:"grantId"`
	Key     string `json:"key"`
}

func (v systemVault) load(slot string) (*credential, error) {
	backend, err := v.backend()
	if err != nil {
		return nil, err
	}
	items, err := backend.open()
	if err != nil {
		return nil, vaultError(err)
	}
	defer items.close()
	return readCredential(items, slot, backend.temporary)
}

func readCredential(items vaultItems, slot string, temporary bool) (*credential, error) {
	raw, err := items.get(slot)
	if errors.Is(err, keyring.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, vaultError(err)
	}
	var value credential
	if json.Unmarshal([]byte(raw), &value) != nil || value.Gateway != "" || value.ExpiresAt.IsZero() {
		return nil, storageError
	}
	if temporary && !time.Now().Before(value.ExpiresAt) {
		return nil, nil
	}
	rawKey, err := items.get(slot + ".gateway")
	if err != nil {
		// Linux keyring timeouts are in whole seconds. Treat a just-expired
		// half as signed out rather than blocking logout or the next login.
		if temporary && errors.Is(err, keyring.ErrNotFound) && time.Until(value.ExpiresAt) <= time.Second {
			return nil, nil
		}
		return nil, vaultError(err)
	}
	var item gatewayItem
	if json.Unmarshal([]byte(rawKey), &item) != nil || item.GrantID != value.GrantID {
		return nil, storageError
	}
	value.Gateway = item.Key
	if !value.valid(slot) {
		return nil, storageError
	}
	if temporary {
		if remaining := time.Until(value.ExpiresAt); remaining <= 0 {
			return nil, nil
		} else if remaining > sessionTTL {
			return nil, sessionUnreadable
		}
	}
	return &value, nil
}

func validSessionExpiry(expires, now time.Time) bool {
	return expires.After(now) && !expires.After(now.Add(sessionTTL))
}

func (v systemVault) save(slot string, c *credential) error {
	if !c.valid(slot) {
		return storageError
	}
	backend, err := v.backend()
	if err != nil {
		return err
	}
	if backend.temporary && !validSessionExpiry(c.ExpiresAt, time.Now()) {
		return invalidPair
	}
	// Check both sizes before changing either slot, including the UTF-8
	// account name and any optional audit fields in the personal record.
	gateway, err := encodeItem(gatewayItem{c.GrantID, c.Gateway}, backend.byteLimit)
	if err != nil {
		return err
	}
	personal := *c
	personal.Gateway = ""
	body, err := encodeItem(personal, backend.byteLimit)
	if err != nil {
		return err
	}
	items, err := backend.open()
	if err != nil {
		return vaultError(err)
	}
	defer items.close()
	// Write the gateway first: until the personal item is committed, a new
	// pending slot is invisible. Keep pending throughout promotion to current.
	if err := writeVerified(items, slot+".gateway", gateway, c.ExpiresAt); err != nil {
		return err
	}
	return writeVerified(items, slot, body, c.ExpiresAt)
}

func encodeItem(value any, limit int) (string, error) {
	// Vault JSON is never HTML. HTML escaping can expand a valid 1024-byte
	// gateway key beyond Windows Credential Manager's 2560-byte limit.
	var buf strings.Builder
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return "", storageError
	}
	raw := strings.TrimSuffix(buf.String(), "\n")
	if limit > 0 && len(raw) > limit {
		return "", keyringCapacity
	}
	return raw, nil
}

func writeVerified(items vaultItems, slot, raw string, expires time.Time) error {
	if err := items.set(slot, raw, expires); err != nil {
		return vaultError(err)
	}
	// A successful write alone is not enough before invalidating an older grant.
	recovered, err := items.get(slot)
	if err != nil {
		return vaultError(err)
	}
	if recovered != raw {
		return storageError
	}
	return nil
}

func (v systemVault) remove(slot string) error {
	backend, err := v.backend()
	if err != nil {
		return err
	}
	items, err := backend.open()
	if err != nil {
		return vaultError(err)
	}
	defer items.close()
	return removePair(items, slot)
}

func removePair(items vaultItems, slot string) error {
	for _, name := range []string{slot, slot + ".gateway"} {
		if err := items.remove(name); err != nil && !errors.Is(err, keyring.ErrNotFound) {
			return vaultError(err)
		}
	}
	return nil
}

// This empty, per-environment OS lock contains no login metadata or credentials.
func lockSession() (func(), error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, storageError
	}
	dir := filepath.Join(cache, "laicai-cli")
	if os.MkdirAll(dir, 0700) != nil {
		return nil, storageError
	}
	lock := flock.New(filepath.Join(dir, environment+".lock"))
	acquired, err := lock.TryLock()
	if err != nil {
		return nil, storageError
	}
	if !acquired {
		return nil, newProblem(3, "AUTH_BUSY", "另一条登录或退出命令正在执行，请先完成它。")
	}
	return func() { _ = lock.Unlock() }, nil
}
