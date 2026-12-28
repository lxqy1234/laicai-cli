package release

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/lxqy1234/laicai-cli/bootstrap"
)

const (
	releases    = "https://github.com/" + Repository + "/releases/"
	assetPrefix = "/github-production-release-asset/1506727659/"
)

var (
	assetID    = regexp.MustCompile(`^[a-zA-Z0-9-]+$`)
	ErrNetwork = errors.New("无法下载 GitHub Release，请检查网络并重试。未切换版本")
	ErrSize    = errors.New("下载文件大小与签名清单不符，未执行该文件")
)

// GitHub intentionally has no reference to a BI session or credential vault.
// A private transport can be supplied by this package's tests only.
type GitHub struct {
	transport http.RoundTripper
}

func assetName(platform string) string {
	name := "laicai-cli-" + platform
	if platform == "windows-amd64" {
		name += ".exe"
	}
	return name
}

func allowedRedirect(u *url.URL, asset string) bool {
	if u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.RawPath != "" {
		return false
	}
	switch u.Host {
	case "github.com":
		// GitHub's latest link resolves to an explicit tag. Program URLs
		// are already pinned to the version in the signed manifest.
		if asset != "manifest.json" && asset != "manifest.sig" &&
			asset != "manifest-linux.json" && asset != "manifest-linux.sig" {
			return false
		}
		prefix := "/" + Repository + "/releases/download/"
		suffix := "/" + asset
		tag, ok := strings.CutPrefix(u.Path, prefix)
		if !ok || u.RawQuery != "" || !strings.HasSuffix(tag, suffix) {
			return false
		}
		tag = strings.TrimSuffix(tag, suffix)
		return tag != "" && tag != "." && tag != ".." && !strings.Contains(tag, "/")
	case "release-assets.githubusercontent.com", "objects.githubusercontent.com":
		id, ok := strings.CutPrefix(u.Path, assetPrefix)
		return ok && assetID.MatchString(id)
	}
	return false
}

func (g GitHub) fetch(ctx context.Context, location, name string, limit int64, dst io.Writer) error {
	client := http.Client{Transport: g.transport, Timeout: 3 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 3 || !allowedRedirect(req.URL, name) {
				return http.ErrUseLastResponse
			}
			req.Header.Del("Referer")
			return nil
		}}
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, releases+location+"/"+name, nil)
		if err != nil {
			return ErrInvalid
		}
		req.Header.Set("Accept-Encoding", "identity")
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ErrNetwork
			}
			continue // no bytes have been written
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			if resp.StatusCode == http.StatusNotFound && name == "manifest-linux.json" {
				// Older releases predate the Linux channel. A failed request
				// for the signature or program is not a missing platform.
				return ErrPlatform
			}
			if resp.StatusCode == 403 || resp.StatusCode == 410 || resp.StatusCode >= 500 {
				continue // request a fresh redirect once
			}
			return ErrNetwork
		}
		if resp.ContentLength > limit {
			resp.Body.Close()
			return ErrSize
		}
		n, err := io.Copy(dst, io.LimitReader(resp.Body, limit+1))
		resp.Body.Close()
		if err != nil {
			return ErrNetwork
		}
		if n > limit {
			return ErrSize
		}
		return nil
	}
	return ErrNetwork
}

func (g GitHub) Check(ctx context.Context) (Offer, error) {
	const latest = "latest/download"
	name := bootstrap.ManifestName(Platform())
	if name == "" {
		return Offer{}, ErrPlatform
	}
	var body, sig bytes.Buffer
	if err := g.fetch(ctx, latest, name+".json", 32768, &body); err != nil {
		return Offer{}, err
	}
	if err := g.fetch(ctx, latest, name+".sig", 128, &sig); err != nil {
		return Offer{}, err
	}
	return (Signed{body.Bytes(), strings.TrimSpace(sig.String())}).Verify(PublicKey(), Platform(), time.Now())
}

func (g GitHub) Download(ctx context.Context, offer Offer, dst *os.File) error {
	if !offer.ExpiresAt.After(time.Now()) || !publicVersion(offer.Version) || offer.Target.Platform != Platform() ||
		bootstrap.ManifestName(offer.Target.Platform) == "" ||
		!offer.Target.Program.Valid() {
		return ErrInvalid
	}
	size := offer.Target.Program.Size
	if err := g.fetch(ctx, "download/v"+offer.Version, assetName(offer.Target.Platform), size, dst); err != nil {
		return err
	}
	fi, err := dst.Stat()
	if err != nil || fi.Size() != size {
		return ErrSize
	}
	// install.prepare rechecks the digest on disk before granting execution.
	return nil
}
