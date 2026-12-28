package desktop

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

type message struct {
	Issuer        string `json:"iss"`
	Audience      string `json:"aud"`
	Issued        int64  `json:"iat"`
	Deadline      int64  `json:"exp"`
	Flow          string
	Port          int
	Kind          string
	Proof         string
	UserCode      string `json:"userCode,omitempty"`
	SourceGrantID string `json:"sourceGrantId"`
	credential
}

type result struct {
	status Status
	err    error
}

type receiver struct {
	client       *Client
	key          *rsa.PrivateKey
	original     *credential
	flow, host   string
	port         int
	done         chan result
	mu           sync.Mutex
	proved, used bool
}

func (r *receiver) unpack(raw string) (message, error) {
	var m message
	encrypted, err := jose.ParseEncryptedCompact(raw, []jose.KeyAlgorithm{jose.RSA_OAEP_256}, []jose.ContentEncryption{jose.A256GCM})
	if err != nil || encrypted.Header.ExtraHeaders[jose.HeaderContentType] != "JWT" || encrypted.Header.ExtraHeaders["zip"] != nil {
		return m, invalidPair
	}
	signed, err := encrypted.Decrypt(r.key)
	if err != nil {
		return m, invalidPair
	}
	jws, err := jose.ParseSignedCompact(string(signed), []jose.SignatureAlgorithm{jose.EdDSA})
	if err != nil || len(jws.Signatures) != 1 ||
		jws.Signatures[0].Protected.ExtraHeaders[jose.HeaderType] != "laicai-cli-v2+jwt" {
		return m, invalidPair
	}
	payload, err := jws.Verify(ed25519.PublicKey(r.client.pin))
	now := time.Now().Unix()
	audience := "laicai-cli-v2"
	if r.port == 0 {
		audience = deviceAudience
	}
	if err != nil || json.Unmarshal(payload, &m) != nil || m.Issuer != "app_17k49d85t9k" || m.Audience != audience ||
		m.Flow != r.flow || m.Port != r.port || m.Deadline <= now || m.Issued > now+30 ||
		m.Deadline <= m.Issued || m.Deadline-m.Issued > 300 {
		return message{}, invalidPair
	}
	return m, nil
}

func (r *receiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	invalid := func() {
		showReceipt(w, http.StatusBadRequest, "未接受本次回传", "请回到原授权页，核对配对状态。")
	}
	if req.Host != r.host || req.URL.Path != "/receive/"+r.flow || req.Method != "POST" || req.URL.RawQuery != "" {
		http.NotFound(w, req)
		return
	}
	// Chrome can mark an HTTPS -> loopback form POST as Origin: null. The
	// client validates the pinned signature and this ephemeral recipient instead.
	base, _ := url.Parse(r.client.server.base)
	origin := req.Header.Get("Origin")
	mimeType, _, _ := mime.ParseMediaType(req.Header.Get("Content-Type"))
	if (origin != "" && origin != "null" && origin != base.Scheme+"://"+base.Host) ||
		mimeType != "application/x-www-form-urlencoded" {
		invalid()
		return
	}
	req.Body = http.MaxBytesReader(w, req.Body, 16384)
	if req.ParseForm() != nil || len(req.PostForm) != 1 || len(req.PostForm["sealed"]) != 1 {
		invalid()
		return
	}
	r.mu.Lock()
	if r.used {
		r.mu.Unlock()
		invalid()
		return
	}
	m, err := r.unpack(req.PostForm.Get("sealed"))
	if err != nil {
		r.mu.Unlock()
		invalid()
		return
	}
	if m.Kind == "challenge" && !r.proved && validProof.MatchString(m.Proof) {
		r.proved = true
		r.mu.Unlock()
		// The one-use challenge response is not a credential. Only the original
		// signed-in browser tab can redeem it. It never appears in an HTTP query.
		w.Header().Set("Location", r.client.server.base+"/cli/authorize#flow="+r.flow+"&proof="+m.Proof)
		w.WriteHeader(http.StatusSeeOther)
		return
	}
	if !r.proved || (m.Kind != "issue" && m.Kind != "refresh" && m.Kind != "cancel") {
		r.mu.Unlock()
		invalid()
		return
	}
	r.used = true
	r.mu.Unlock()
	var outcome result
	if m.Kind == "cancel" {
		outcome.err = newProblem(3, "CANCELLED", "已取消本次授权，原授权不变。")
	} else {
		// Closing the browser tab must not abort a keychain write or leave an
		// already sent activation in an ambiguous state.
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
		defer cancel()
		outcome.status, outcome.err = r.client.accept(ctx, m, r.original)
	}
	title, hint := "授权完成", "经营 BI 已核验权限，请回到终端查数。"
	if outcome.err != nil {
		title, hint = "尚未确认授权", "请查看本机终端的处理提示。无需手动复制任何凭据。"
		if m.Kind == "cancel" {
			title, hint = "已取消授权", "原授权保持不变。可以关闭这个页面。"
		}
	}
	showReceipt(w, http.StatusOK, title, hint)
	r.done <- outcome
}

func showReceipt(w http.ResponseWriter, status int, title, hint string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = receipt.Execute(w, struct{ Title, Hint string }{title, hint})
}

var receipt = template.Must(template.New("receipt").Parse(`<!doctype html>
<html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}} · 来菜 CLI</title>
<style>body{margin:0;padding:0 16px;min-height:100dvh;display:flow-root;background:linear-gradient(#edf4ff,#f8fafc);color:#1f2329;font:16px/1.6 system-ui,sans-serif}
main{margin:16vh auto;max-width:416px}header{font-size:18px;font-weight:600;display:flex;align-items:center;gap:10px}
b{font:600 17px/32px monospace;background:#225fc9;color:white;width:32px;text-align:center;border-radius:8px}
section{margin-top:20px;border-radius:16px;background:white;border:1px solid #e2e8f0;padding:28px;box-shadow:0 8px 36px -18px #19376e3d}
h1{margin:0 0 8px;font-size:25px}p{margin:0;color:#475569;font-size:15px}</style>
<main><header><b aria-hidden="true">&gt;_</b>来菜 CLI</header><section><h1>{{.Title}}</h1><p>{{.Hint}}</p></section></main></html>`))

func canBrowse() bool {
	if !hasDesktop() {
		return false
	}
	if runtime.GOOS == "linux" {
		_, err := exec.LookPath("xdg-open")
		return err == nil
	}
	return true
}

func (c *Client) pair(ctx context.Context, original *credential, replace bool, progress io.Writer) (Status, error) {
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		return Status{}, invalidPair
	}
	publicKey, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return Status{}, invalidPair
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return Status{}, newProblem(3, "LOOPBACK_UNAVAILABLE", "无法启动本机接收端。可改用 laicai-cli auth login --device-code，无需开放端口。")
	}
	defer listener.Close()
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return Status{}, invalidPair
	}
	id[6] = (id[6] & 15) | 64
	id[8] = (id[8] & 63) | 128
	flow := fmt.Sprintf("%x-%x-%x-%x-%x", id[0:4], id[4:6], id[6:8], id[8:10], id[10:])
	r := &receiver{client: c, key: key, flow: flow, original: original, host: listener.Addr().String(),
		port: listener.Addr().(*net.TCPAddr).Port, done: make(chan result, 1)}
	web := &http.Server{Handler: r, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		IdleTimeout: 5 * time.Second, MaxHeaderBytes: 8192, ErrorLog: log.New(io.Discard, "", 0)}
	stopped := make(chan struct{})
	go func() { _ = web.Serve(listener); close(stopped) }()
	defer func() {
		stop, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = web.Shutdown(stop)
	}()
	fields := url.Values{"flow": {flow}, "port": {strconv.Itoa(r.port)},
		"pk": {base64.RawURLEncoding.EncodeToString(publicKey)}, "audit": {"v2.1"}}
	if original != nil {
		fields.Set("grantId", original.GrantID)
		if replace {
			fields.Set("replace", "1")
		}
	}
	if _, err := fmt.Fprintf(progress, "配对号 %s-%s  ·  请在本机浏览器核对账号和配对号后确认。\n本人确认设备审计后，向经营 BI 加密上报安装实例、设备名、可用的 MAC 地址、系统、架构、环境和版本。\n",
		strings.ToUpper(flow[:3]), strings.ToUpper(flow[3:6])); err != nil || ctx.Err() != nil {
		return r.interrupt(newProblem(3, "CANCELLED", "未确认配对号，未打开浏览器，原授权不变。"))
	}
	if c.open(c.server.base+"/cli/authorize#"+fields.Encode()) != nil {
		return r.interrupt(newProblem(3, "BROWSER_UNAVAILABLE", "无法打开默认浏览器。请运行 laicai-cli auth login --device-code，用本人手机或电脑确认。"))
	}
	timer := time.NewTimer(7 * time.Minute)
	defer timer.Stop()
	select {
	case response := <-r.done:
		return response.status, response.err
	case <-stopped:
		return r.interrupt(newProblem(3, "LOOPBACK_CLOSED", "本机接收意外终止，请重新登录。"))
	case <-timer.C:
		return r.interrupt(stale)
	case <-ctx.Done():
		return r.interrupt(newProblem(3, "LOGIN_INTERRUPTED", "已停止等待。若此前已确认授权，请再次运行 auth login 核实激活结果。"))
	}
}

// Do not unlock the session while a callback is saving or activating a grant.
// Either cancel before acceptance or wait for the one accepted operation.
func (r *receiver) interrupt(reason error) (Status, error) {
	r.mu.Lock()
	inFlight := r.used
	r.used = true
	r.mu.Unlock()
	if inFlight {
		outcome := <-r.done
		return outcome.status, outcome.err
	}
	return Status{}, reason
}
