// Package desktop owns the authenticated, direct BI connection. It does not
// import credentials from browsers, configuration files, flags, or CLI 1.x.
package desktop

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"io"
	"time"

	"github.com/lxqy1234/laicai-cli/internal/bi"
)

// Release builds pin only the signer's public key with -ldflags -X. No signing
// private key or gateway credential belongs in any distributed binary.
var signerPublic string

type Client struct {
	server gateway
	store  vault
	pin    ed25519.PublicKey
	open   func(string) error
}

func New() *Client {
	pin, err := base64.RawURLEncoding.DecodeString(signerPublic)
	if err != nil || len(pin) != ed25519.PublicKeySize {
		pin = nil
	}
	return &Client{server: fixedGateway(baseURL), store: systemVault{}, pin: pin, open: openBrowser}
}

func (c *Client) Configured() bool { return len(c.pin) == ed25519.PublicKeySize }
func Environment() string          { return environment }

type Status struct {
	OK             bool    `json:"ok"`
	Mode           string  `json:"mode"`
	Status         string  `json:"status"`
	Account        *string `json:"account"`
	ExpiresAt      *string `json:"expiresAt"`
	Gateway        string  `json:"gatewayStatus"`
	LastVerifiedAt *string `json:"lastVerifiedAt"`
	Notice         string  `json:"notice"`
}

func instant(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	v := t.Local().Format(time.RFC3339)
	return &v
}

func status(active *credential) Status {
	s := Status{OK: true, Mode: "local", Status: "not_connected", Gateway: "not_configured", Notice: "本机尚未登录来菜 CLI 2.0。"}
	if active == nil {
		return s
	}
	s.Account = &active.Account
	s.ExpiresAt = instant(active.ExpiresAt)
	s.LastVerifiedAt = instant(active.Verified)
	s.Gateway = "saved"
	s.Status = "saved"
	s.Notice = "本机已保存授权；本次未联网核验。"
	if !active.ExpiresAt.After(time.Now()) {
		s.Status = "expired"
		s.Notice = "个人凭证已到期，请运行 laicai-cli auth login。"
	}
	return s
}

// Once activation may have been sent, the previous credential is no longer
// a safe fallback. A pending record always takes precedence.
func (c *Client) latest() (*credential, error) {
	p, err := c.store.load(pending)
	if err != nil || p != nil {
		return p, err
	}
	return c.store.load(current)
}

const pendingNotice = "上次激活尚未核实，请再次运行 laicai-cli auth login 恢复。"

func (c *Client) Status() (Status, error) {
	a, err := c.latest()
	if err != nil {
		return Status{}, err
	}
	s := status(a)
	if a != nil && a.Activation != "" {
		s.Status = "pending"
		s.Notice = pendingNotice
	}
	return s, nil
}

func (c *Client) forRead(ctx context.Context, diagnose bool) (*credential, error) {
	a, err := c.latest()
	if err != nil {
		return nil, err
	}
	if a == nil {
		if !c.Configured() {
			return nil, &Problem{3, "LOGIN_REQUIRED", "尚未登录。此构建未绑定授权公钥，无法登录，请联系管理员获取可授权版本。"}
		}
		return nil, needsLogin
	}
	waiting := a.Activation != ""
	if !waiting && !a.ExpiresAt.After(time.Now()) {
		return nil, &Problem{3, "SHARE_EXPIRED", "个人凭证已到期，请运行 laicai-cli auth login。"}
	}
	// Even when activation returned an ambiguous 403, doctor can probe the
	// gateway without sending a personal token or replaying the activation.
	if diagnose {
		if err := c.server.ping(ctx, a); err != nil {
			if problem, ok := err.(*Problem); waiting && ok && problem.Code == "GATEWAY_DENIED" {
				return nil, &Problem{3, "PENDING_GATEWAY_DENIED", "网关探测被拒绝，上次激活结果未知。请先在经营 BI 的「来菜CLI」页面核对个人授权，并联系管理员检查网关配置。请勿直接清除本机记录。"}
			}
			return nil, err
		}
		if waiting {
			return nil, &Problem{3, "ACTIVATION_PENDING", "网关基础探测通过。" + pendingNotice + "若仍被拒绝，请管理员核对激活和目录接口权限。"}
		}
	}
	if waiting {
		return nil, &Problem{3, "ACTIVATION_PENDING", pendingNotice}
	}
	return a, nil
}

func (c *Client) Login(ctx context.Context, replace bool, progress io.Writer) (Status, error) {
	if !c.Configured() {
		return Status{}, &Problem{3, "SIGNER_NOT_CONFIGURED", "本构建未绑定 BI 签发公钥，已停止登录。请使用已配置的来菜 CLI 2.0 构建。"}
	}
	release, err := lockSession()
	if err != nil {
		return Status{}, err
	}
	defer release()
	p, err := c.store.load(pending)
	if err != nil {
		return Status{}, err
	}
	if p != nil {
		return c.finish(ctx, p)
	}
	original, err := c.store.load(current)
	if err != nil {
		return Status{}, err
	}
	// The browser must still prove ownership of an expired or replaced grant.
	// BI chooses renewal vs. new issuance from its live state, not our clock.
	return c.pair(ctx, original, replace, progress)
}

func (c *Client) accept(ctx context.Context, m message, original *credential) (Status, error) {
	next := m.credential
	if !next.ExpiresAt.After(time.Now()) {
		return Status{}, invalidPair
	}
	if m.Kind == "refresh" {
		if original == nil || next.Token != "" || next.Activation != "" ||
			next.GrantID != original.GrantID || !next.ExpiresAt.Equal(original.ExpiresAt) {
			return Status{}, invalidPair
		}
		next.Token = original.Token
		if !next.valid(current) {
			return Status{}, invalidPair
		}
		return c.verifyAndSave(ctx, &next, false)
	}
	source := ""
	if original != nil {
		source = original.GrantID
	}
	if m.Kind != "issue" || m.SourceGrantID != source || next.GrantID == source || !next.valid(pending) {
		return Status{}, invalidPair
	}
	if err := c.store.save(pending, &next); err != nil {
		return Status{}, err
	}
	return c.finish(ctx, &next)
}

func (c *Client) finish(ctx context.Context, p *credential) (Status, error) {
	err := c.server.activate(ctx, p)
	if err == lostResponse && ctx.Err() == nil {
		err = c.server.activate(ctx, p)
	}
	if err != nil {
		if p, ok := err.(*Problem); ok && p.Code == "CLI_PAIR_CONFLICT" {
			// A different grant has replaced the reviewed one. This operation
			// cannot and must not be retried against the new grant.
			if e := c.store.remove(pending); e != nil {
				return Status{}, e
			}
			return Status{}, err
		}
		if err != stale && !isInactive(err) {
			return Status{}, err
		}
		// A committed activation can outlive its idempotence receipt. Probe the
		// SAME pending token, never silently create a second one.
		if _, verifyErr := c.server.catalog(ctx, p); verifyErr != nil {
			if isInactive(verifyErr) {
				if e := c.store.remove(pending); e != nil {
					return Status{}, e
				}
				return Status{}, stale
			}
			return Status{}, verifyErr
		}
		return c.promote(p, true)
	}
	return c.verifyAndSave(ctx, p, true)
}

func isInactive(err error) bool {
	p, ok := err.(*Problem)
	return ok && (p.Code == "SHARE_INVALID" || p.Code == "SHARE_EXPIRED" || p.Code == "SHARE_REVOKED")
}

func (c *Client) verifyAndSave(ctx context.Context, next *credential, issued bool) (Status, error) {
	if _, err := c.server.catalog(ctx, next); err != nil {
		return Status{}, err
	}
	return c.promote(next, issued)
}

func (c *Client) promote(next *credential, issued bool) (Status, error) {
	verified := *next
	verified.Activation = ""
	verified.Verified = time.Now().UTC()
	if err := c.store.save(current, &verified); err != nil {
		return Status{}, err
	}
	if issued {
		if err := c.store.remove(pending); err != nil {
			return Status{}, err
		}
	}
	s := status(&verified)
	s.Mode = "live"
	s.Gateway = "verified"
	s.Status = "verified"
	s.Notice = "已授权，经营 BI 已核验本人目录。"
	if !issued {
		s.Notice = "已核验并更新网关配置，个人授权及到期时间不变。"
	}
	return s, nil
}

func (c *Client) Logout(ctx context.Context, localOnly bool) (Status, error) {
	release, err := lockSession()
	if err != nil {
		return Status{}, err
	}
	defer release()
	for _, slot := range []string{pending, current} {
		if !localOnly {
			a, err := c.store.load(slot)
			if err != nil {
				return Status{}, err
			}
			if a != nil {
				if err := c.server.revoke(ctx, a); err != nil && !isInactive(err) {
					return Status{}, &Problem{6, "REVOCATION_UNCONFIRMED", "未确认服务端撤销，已保留本机凭据。请在经营 BI 的「来菜CLI」页面撤销后重试，或用 auth logout --local 只清本机。"}
				}
			}
		}
		if err := c.store.remove(slot); err != nil {
			return Status{}, err
		}
	}
	s := status(nil)
	s.Notice = "本机已退出。"
	if localOnly {
		s.Notice = "仅清理了本机凭据，未向服务端确认撤销。"
	}
	return s, nil
}

func (c *Client) Schema(ctx context.Context) (bi.Catalog, error) {
	a, err := c.forRead(ctx, false)
	if err != nil {
		return bi.Catalog{}, err
	}
	return c.server.catalog(ctx, a)
}

type Identity struct {
	OK           bool    `json:"ok"`
	Mode         string  `json:"mode"`
	Account      string  `json:"account"`
	Role         string  `json:"role"`
	Scope        string  `json:"scopeSummary"`
	DatasetCount int     `json:"datasetCount"`
	ExpiresAt    *string `json:"expiresAt"`
}

func (c *Client) WhoAmI(ctx context.Context, diagnose bool) (Identity, error) {
	a, err := c.forRead(ctx, diagnose)
	if err != nil {
		return Identity{}, err
	}
	catalog, err := c.server.catalog(ctx, a)
	if err != nil {
		if p, ok := err.(*Problem); diagnose && ok && p.Code == "ACCESS_UNCONFIRMED" {
			return Identity{}, &Problem{4, "SCHEMA_DENIED", "网关基础探测通过，但目录访问被拒绝。请核对个人权限和网关 Key 的目录接口范围。"}
		}
		return Identity{}, err
	}
	return Identity{true, "live", a.Account, catalog.RoleName, catalog.Scope.Summary, len(catalog.Datasets), instant(a.ExpiresAt)}, nil
}

func (c *Client) Overview(ctx context.Context, r bi.Request) (bi.Result, error) {
	var result bi.Result
	a, err := c.forRead(ctx, false)
	if err != nil {
		return result, err
	}
	catalog, err := c.server.catalog(ctx, a)
	if err != nil {
		return result, err
	}
	if _, err = catalog.CheckOverview(r); err != nil {
		return result, err
	}
	if err = c.server.send(ctx, a, r.URI(), &result); err != nil {
		return bi.Result{}, err
	}
	if !result.MatchesOverview(r, catalog.Scope) {
		return bi.Result{}, badResponse
	}
	return result, nil
}
