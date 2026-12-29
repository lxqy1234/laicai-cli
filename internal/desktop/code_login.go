package desktop

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"runtime"
	"time"

	"github.com/lxqy1234/laicai-cli/internal/version"
)

const (
	deviceAudience = "laicai-cli-device-v1"
	pollInterval   = 5 * time.Second
)

var (
	deviceCodePattern = regexp.MustCompile("^[A-HJ-NP-Z2-9]{8}$")
	deviceUnavailable = newProblem(3, "DEVICE_CODE_UNAVAILABLE", "当前经营 BI 不支持设备码登录。请在 Apple 芯片 Mac 或 Windows x64 电脑上使用本机浏览器授权，或使用经营 BI 网页。")
	deviceCancelled   = newProblem(3, "CANCELLED", "已停止本次配对，原授权不变。")
)

type codeStart struct {
	Step        string `json:"step"`
	PublicKey   string `json:"publicKey"`
	OS          string `json:"os"`
	Arch        string `json:"arch"`
	Environment string `json:"environment"`
	Version     string `json:"version"`
	Temporary   bool   `json:"temporary"`
	GrantID     string `json:"grantId,omitempty"`
	Replace     bool   `json:"replace,omitempty"`
}

type codeStep struct {
	Step    string `json:"step"`
	Attempt string `json:"attempt,omitempty"`
}

type codeReply struct {
	Phase  string `json:"phase"`
	Flow   string `json:"flow,omitempty"`
	Sealed string `json:"sealed,omitempty"`
}

// This is the only pre-login path. It has no access to the credential store,
// no sign-in cookies and no business headers. The platform requires a fresh
// double-submit CSRF pair even on anonymous POSTs. Never follow redirects.
func (g gateway) exchange(ctx context.Context, body any, proof string) (codeReply, *Problem) {
	var result codeReply
	raw, err := json.Marshal(body)
	if err != nil {
		return result, invalidPair
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.base+"/api/bi/cli/device", bytes.NewReader(raw))
	if err != nil || req.URL.Scheme != "https" && !(environment == "dev" && g.base == baseURL) {
		return result, invalidPair
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	csrf := rand.Text()
	req.AddCookie(&http.Cookie{Name: "suda-csrf-token", Value: csrf})
	req.Header.Set("X-Suda-Csrf-Token", csrf)
	if proof != "" {
		req.Header.Set("X-BI-CLI-Proof", proof)
	}
	resp, err := g.http.Do(req)
	if err != nil {
		return result, networkProblem(err)
	}
	defer resp.Body.Close()
	status := resp.StatusCode
	if status >= 300 && status < 400 || status == 401 || status == 404 || status == 405 {
		return result, deviceUnavailable
	}
	const maxBody = 16384
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if status != http.StatusOK {
		if len(data) > maxBody || err != nil {
			data = nil
		}
		problem := remoteProblem(resp, data)
		if status == http.StatusForbidden && problem.Code == "ACCESS_UNCONFIRMED" {
			return result, deviceUnavailable
		}
		if problem.Recovery != nil {
			problem.Recovery.Stage = "device"
		}
		return result, problem
	}
	if err != nil {
		return result, networkProblem(err)
	}
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("<")) {
		return codeReply{}, deviceUnavailable
	}
	if len(data) > maxBody || json.Unmarshal(data, &result) != nil {
		return codeReply{}, badResponse
	}
	return result, nil
}

func waitForPoll(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func interruptedDevice(ctx context.Context) *Problem {
	if ctx.Err() == context.DeadlineExceeded {
		return stale
	}
	return deviceCancelled
}

// Repeat a read only for the same attempt until a response arrives. The BI
// server may resend that exact sealed packet after a lost response, but cannot
// reissue a grant, change accounts or release it to a different attempt.
func (g gateway) pollDevice(ctx context.Context, proof string, wait func(context.Context, time.Duration) error) (string, error) {
	delay := pollInterval
	interval := pollInterval
	request := codeStep{Step: "poll", Attempt: rand.Text()}
	for {
		if wait(ctx, delay) != nil || ctx.Err() != nil {
			return "", interruptedDevice(ctx)
		}
		reply, problem := g.exchange(ctx, request, proof)
		if problem != nil {
			if ctx.Err() != nil {
				return "", interruptedDevice(ctx)
			}
			switch {
			case problem.Code == "NETWORK_TIMEOUT" || problem.Code == "NETWORK_ERROR":
				delay = max(interval, min(2*delay, 30*time.Second))
			case problem.Recovery != nil && problem.Recovery.Action == "wait":
				if problem.Code == "RATE_LIMITED" {
					interval += 5 * time.Second
				}
				delay = max(interval, time.Duration(problem.Recovery.RetryAfterSeconds)*time.Second)
			default:
				return "", problem
			}
			continue
		}
		switch reply.Phase {
		case "waiting":
			request.Attempt = rand.Text()
			delay = interval
		case "cancelled":
			return "", deviceCancelled
		case "delivery":
			return reply.Sealed, nil
		default:
			return "", badResponse
		}
	}
}

func (c *Client) deviceLogin(ctx context.Context, original *credential, replace bool, progress io.Writer) (Status, error) {
	// Shell redirection and agent log capture must not turn into a durable
	// record of a live pairing code. The user completes this step personally.
	if f, ok := progress.(*os.File); ok {
		if !isTerminal(f) {
			return Status{}, newProblem(3, "INTERACTIVE_REQUIRED", "请本人在本机交互式终端运行 laicai-cli auth login。无法使用本机浏览器时，请使用经营 BI 网页。请勿将配对信息写入文件或发送给 Agent 助手。")
		}
	}
	if ctx.Err() != nil {
		return Status{}, interruptedDevice(ctx)
	}
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		return Status{}, invalidPair
	}
	publicKey, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return Status{}, invalidPair
	}
	start := codeStart{
		Step: "start", PublicKey: base64.RawURLEncoding.EncodeToString(publicKey),
		OS: runtime.GOOS, Arch: runtime.GOARCH, Environment: runtimeEnvironment(),
		Version: version.CLI, Temporary: temporaryVault(c.store),
	}
	if original != nil {
		start.GrantID, start.Replace = original.GrantID, replace
	}
	started := time.Now()
	reply, problem := c.server.exchange(ctx, start, "")
	if problem != nil {
		if ctx.Err() != nil {
			return Status{}, interruptedDevice(ctx)
		}
		return Status{}, problem
	}
	if reply.Phase != "challenge" || !validID.MatchString(reply.Flow) {
		return Status{}, invalidPair
	}
	r := receiver{client: c, key: key, flow: reply.Flow}
	challenge, err := r.unpack(reply.Sealed)
	if err != nil || challenge.Kind != "device" || !deviceCodePattern.MatchString(challenge.UserCode) || !validProof.MatchString(challenge.Proof) {
		return Status{}, invalidPair
	}
	code := challenge.UserCode
	proof := challenge.Proof
	deadline := time.Unix(challenge.Deadline, 0)
	if limit := started.Add(5 * time.Minute); deadline.After(limit) {
		deadline = limit
	}
	waiting, stop := context.WithDeadline(ctx, deadline)
	defer stop()
	var sealed string
	var writeFailed bool
	if waiting.Err() != nil {
		err = interruptedDevice(waiting)
	} else {
		_, err = fmt.Fprintf(progress, "请本人用手机或电脑打开 %s/cli/device\n设备码 %s-%s  ·  %s 前有效，请勿转发。\n核对设备、飞书账号和门店范围后再确认。按 Ctrl+C 取消。\n",
			c.server.base, code[:4], code[4:], deadline.Local().Format("15:04:05"))
		if err != nil {
			writeFailed = true
			err = deviceCancelled
		} else {
			sealed, err = c.server.pollDevice(waiting, proof, waitForPoll)
		}
	}
	if err != nil {
		// Do not replay a denied request or a rate-limited exchange. Cancel
		// our own unfinished request only on local interruption.
		if ctx.Err() != nil || writeFailed {
			abort, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_, _ = c.server.exchange(abort, codeStep{Step: "cancel"}, proof)
		}
		return Status{}, err
	}
	m, err := r.unpack(sealed)
	if err != nil || (m.Kind != "issue" && m.Kind != "refresh") || waiting.Err() != nil {
		return Status{}, invalidPair
	}
	// As with a local callback, once a delivery is accepted, finish the
	// pending-vault transaction even if the terminal is interrupted.
	finish, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	return c.accept(finish, m, original)
}
