package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/lxqy1234/laicai-cli/internal/bi"
	"github.com/lxqy1234/laicai-cli/internal/version"
)

type gateway struct {
	base         string
	http         *http.Client
	device       func(string) deviceReport
	overviewFile string
}

func fixedGateway(base string) gateway {
	return gateway{base: base, overviewFile: cachePath("overview-v1"), http: &http.Client{
		Timeout:       45 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func networkProblem(err error) *Problem {
	var transport net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return newProblem(6, "REQUEST_CANCELLED", "已停止等待，不会自动重发请求。")
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &transport) && transport.Timeout()):
		return newProblem(6, "NETWORK_TIMEOUT", "经营 BI 响应超时。请检查网络和服务状态，不要连续重试。").withRecovery(0, "check_service", 0)
	default:
		return lostResponse
	}
}

func (g gateway) send(ctx context.Context, c *credential, path string, target any) error {
	return g.request(ctx, c, path, target, false)
}

func (g gateway) request(ctx context.Context, c *credential, path string, target any, overview bool) error {
	method := http.MethodGet
	switch {
	case path == "/openapi/ai-share/activate", path == "/openapi/ai-share/revoke":
		method = http.MethodPost
	case path == "/openapi/ai-share/ping", path == "/openapi/ai-share/schema",
		strings.HasPrefix(path, "/openapi/ai-share/query?"):
		// These are the only reads that may receive the gateway key.
	default:
		return badResponse
	}
	request, err := http.NewRequestWithContext(ctx, method, g.base+path, nil)
	if err != nil {
		return badResponse
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+c.Gateway)
	request.Header.Set("X-BI-CLI-Version", version.Protocol)
	request.Header.Set("X-BI-CLI-Client", "laicai-cli")
	request.Header.Set("X-BI-CLI-Desktop-Version", version.CLI)
	endpoint, _, _ := strings.Cut(path, "?")
	operation := strings.TrimPrefix(endpoint, "/openapi/ai-share/")
	// Deliberately not a default transport header: installers, releases,
	// callback URLs, old grants and offline commands must never receive it.
	auditKey := c.auditKey()
	if auditKey != nil && g.device != nil && request.URL.Scheme == "https" {
		if header := g.deviceHeader(auditKey, operation, c.DeviceAudit); header != "" {
			request.Header.Set("X-BI-CLI-Device", header)
		}
	}
	// Negotiate only a capability. Local permissions, store lists and prior
	// receipts are never sent as proof of access.
	negotiated := path == "/openapi/ai-share/schema" || strings.HasPrefix(path, "/openapi/ai-share/query?")
	if negotiated {
		request.Header.Set("X-BI-CLI-Policy", bi.AccessHandshake)
	}
	// Older BI servers ignore this optional projection and return a full
	// catalog. Both responses pass through the same local scope validation.
	if overview && path == "/openapi/ai-share/schema" {
		request.Header.Set("X-BI-CLI-Preflight", "realtime")
	}
	if path != "/openapi/ai-share/ping" {
		request.Header.Set("X-BI-Share-Token", c.Token)
	}
	if path == "/openapi/ai-share/activate" {
		request.Header.Set("X-BI-CLI-Proof", c.Activation)
	}
	res, err := g.http.Do(request)
	if err != nil {
		return networkProblem(err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		return newProblem(6, "REDIRECT_BLOCKED", "经营 BI 返回了重定向，已停止，没有转发认证头。")
	}
	// Preserve a gateway status even if the provider returns an oversized
	// HTML page or closes an error body early. A 4xx is not a lost activation.
	if res.StatusCode != http.StatusOK {
		const maxErrorBody = 64 << 10
		body, err := io.ReadAll(io.LimitReader(res.Body, maxErrorBody+1))
		if err != nil || len(body) > maxErrorBody {
			body = nil
		}
		if negotiated && (res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden) {
			g.clearOverview()
		}
		failure := remoteProblem(res, body)
		if r := failure.Recovery; r != nil {
			// Report only the allowlisted operation, never its filters or URL.
			r.Stage = operation
			if method == http.MethodGet && (r.Action == "wait" || r.Action == "contact_admin") {
				now := time.Now()
				delay := 0
				if r.Action == "contact_admin" {
					delay = retryDelay(res.Header, now, 0)
				}
				if !savePause(failure, now, delay) {
					r.PauseNotShared = true
					failure.Message += " 本机未能共享暂停状态，请同时暂停其他会话的查数。"
				}
			}
		}
		return failure
	}
	const limit = 32 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return networkProblem(err)
	}
	if len(data) > limit {
		return badResponse
	}
	if auditKey != nil && bytes.Contains(data, []byte(c.DeviceKey)) {
		return badResponse
	}
	for _, secret := range []string{c.Gateway, c.Token, c.Activation, request.Header.Get("X-BI-CLI-Device")} {
		if secret != "" && bytes.Contains(data, []byte(secret)) {
			return badResponse
		}
	}
	if json.Unmarshal(data, target) != nil {
		return badResponse
	}
	return nil
}

func (g gateway) catalog(ctx context.Context, c *credential) (bi.Catalog, error) {
	v, err := g.readCatalog(ctx, c, false)
	return v.Catalog, err
}

func (g gateway) readCatalog(ctx context.Context, c *credential, overview bool) (catalogReply, error) {
	var v catalogReply
	if err := g.request(ctx, c, bi.Schema().URI(), &v, overview); err != nil {
		return v, err
	}
	if !v.OK || v.SchemaVersion != "1.0" || v.Datasets == nil || v.RoleName == "" ||
		v.Scope.AllowedStoreIDs == nil || v.Scope.StoreCount != len(v.Scope.AllowedStoreIDs) ||
		(v.AccessVersion != "" && !accessVersionPattern.MatchString(v.AccessVersion)) {
		g.clearOverview()
		return catalogReply{}, badResponse
	}
	g.saveOverview(c, v, time.Now())
	return v, nil
}

func (g gateway) activate(ctx context.Context, c *credential) error {
	var result struct {
		OK        bool
		GrantID   string
		ExpiresAt time.Time
	}
	err := g.send(ctx, c, "/openapi/ai-share/activate", &result)
	if err != nil {
		return err
	}
	if !result.OK || result.GrantID != c.GrantID || !result.ExpiresAt.Equal(c.ExpiresAt) {
		return badResponse
	}
	return nil
}

func (g gateway) revoke(ctx context.Context, c *credential) error {
	var result struct{ OK, Revoked bool }
	if err := g.send(ctx, c, "/openapi/ai-share/revoke", &result); err != nil {
		return err
	}
	if !result.OK || !result.Revoked {
		return badResponse
	}
	return nil
}

func (g gateway) ping(ctx context.Context, c *credential) error {
	var status struct{ OK, Enabled, ForceUpdate bool }
	err := g.send(ctx, c, "/openapi/ai-share/ping", &status)
	if p, ok := err.(*Problem); ok && p.Code == "ACCESS_UNCONFIRMED" {
		return newProblem(3, "GATEWAY_DENIED", "网关探测被拒绝，个人凭证状态未知。请用原账号运行 laicai-cli auth login 更新网关配置。")
	}
	if err != nil {
		return err
	}
	if status.ForceUpdate {
		return newProblem(42, "CLI_VERSION_UNSUPPORTED", "请先更新来菜 CLI 2.0。")
	}
	if !status.OK || !status.Enabled {
		return badResponse
	}
	return nil
}
