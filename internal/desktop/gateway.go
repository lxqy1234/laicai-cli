package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/lxqy1234/laicai-cli/internal/bi"
	"github.com/lxqy1234/laicai-cli/internal/version"
)

type gateway struct {
	base string
	http *http.Client
}

func fixedGateway(base string) gateway {
	return gateway{base, &http.Client{
		Timeout:       45 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (g gateway) send(ctx context.Context, c *credential, path string, target any) error {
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
	if path != "/openapi/ai-share/ping" {
		request.Header.Set("X-BI-Share-Token", c.Token)
	}
	if path == "/openapi/ai-share/activate" {
		request.Header.Set("X-BI-CLI-Proof", c.Activation)
	}
	res, err := g.http.Do(request)
	if err != nil {
		return lostResponse
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		return &Problem{6, "REDIRECT_BLOCKED", "经营 BI 返回了重定向，已停止，没有转发认证头。"}
	}
	const limit = 32 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return lostResponse
	}
	if len(data) > limit {
		return badResponse
	}
	if res.StatusCode != http.StatusOK {
		return remoteProblem(res, data)
	}
	for _, secret := range []string{c.Gateway, c.Token, c.Activation} {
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
	var v bi.Catalog
	if err := g.send(ctx, c, bi.Schema().URI(), &v); err != nil {
		return v, err
	}
	if !v.OK || v.SchemaVersion != "1.0" || v.Datasets == nil || v.RoleName == "" ||
		v.Scope.AllowedStoreIDs == nil || v.Scope.StoreCount != len(v.Scope.AllowedStoreIDs) {
		return bi.Catalog{}, badResponse
	}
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
		return &Problem{3, "GATEWAY_DENIED", "网关探测被拒绝，个人凭证状态未知。请用原账号运行 laicai-cli auth login 更新网关配置。"}
	}
	if err != nil {
		return err
	}
	if status.ForceUpdate {
		return &Problem{42, "CLI_VERSION_UNSUPPORTED", "请先更新来菜 CLI 2.0。"}
	}
	if !status.OK || !status.Enabled {
		return badResponse
	}
	return nil
}
