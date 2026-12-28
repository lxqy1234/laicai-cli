package desktop

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Problem contains only application-authored messages. Never surface HTTP bodies,
// database exceptions, Keychain errors, or the command line of a failed launcher.
type Problem struct {
	Exit     int
	Code     string
	Message  string
	Recovery *Recovery
}

// Recovery is a next step, not permission to replay a request. Only the local
// client supplies it. In particular a proxy cannot instruct the CLI to log in.
type Recovery struct {
	HTTPStatus        int    `json:"httpStatus,omitempty"`
	Action            string `json:"action"`
	Stage             string `json:"stage,omitempty"`
	RetryAfterSeconds int    `json:"retryAfterSeconds,omitempty"`
	Local             bool   `json:"local,omitempty"`
	PauseNotShared    bool   `json:"pauseNotShared,omitempty"`
	Cause             string `json:"cause,omitempty"`
}

func newProblem(exit int, code, message string) *Problem {
	return &Problem{Exit: exit, Code: code, Message: message}
}

func (p *Problem) withRecovery(status int, action string, seconds int) *Problem {
	result := *p
	result.Recovery = &Recovery{HTTPStatus: status, Action: action, RetryAfterSeconds: seconds}
	return &result
}

func (p *Problem) Error() string { return p.Message }

var (
	needsLogin   = newProblem(3, "LOGIN_REQUIRED", "请先运行 laicai-cli auth login，在浏览器确认授权。")
	badResponse  = newProblem(6, "INVALID_RESPONSE", "经营 BI 响应不符合协议，未使用返回数据。")
	storageError = newProblem(1, "KEYRING_UNAVAILABLE", "无法读写系统凭据库。请解锁后重试，不要把密钥写入文件或传给 AI。")
	lostResponse = newProblem(6, "NETWORK_ERROR", "未收到经营 BI 的有效响应，请检查网络后重试。")
	stale        = newProblem(3, "PAIR_EXPIRED", "配对已失效。请运行 laicai-cli auth login 重新确认。")
	invalidPair  = newProblem(3, "PAIR_INVALID", "无法验证签发端、配对号或有效期，未保存本次回传。")
)

func remoteProblem(res *http.Response, data []byte) *Problem {
	var reply struct{ Error struct{ Code string } }
	if json.Unmarshal(data, &reply) != nil {
		reply.Error.Code = ""
	}
	// Only matching status/code pairs may discard local state. A proxy
	// failure or generic 403 is not evidence of personal token revocation.
	code := reply.Error.Code
	switch res.StatusCode {
	case http.StatusUnauthorized:
		if code == "SHARE_REVOKED" {
			return newProblem(3, code, "本次授权已注销。请运行 laicai-cli auth login，由本人在浏览器重新验证。")
		}
		if code == "SHARE_INVALID" || code == "SHARE_EXPIRED" {
			return newProblem(3, code, "个人凭证无效或已到期。请运行 laicai-cli auth login。")
		}
	case http.StatusGone:
		if code == "CLI_PAIR_EXPIRED" {
			return stale
		}
	case http.StatusConflict:
		if code == "CLI_PAIR_CONFLICT" {
			return newProblem(3, code, "原授权已经改变，未执行替换。请重新核对账号后登录。")
		}
	case http.StatusForbidden:
		switch code {
		case "CLI_DISABLED", "DATASET_FORBIDDEN", "SCOPE_FORBIDDEN", "DYNAMIC_QUERY_DISABLED":
			return newProblem(4, code, "当前账号未获准使用 CLI、该数据集或所选门店。请在经营 BI 核对权限。")
		case "CLI_VERSION_UNSUPPORTED":
			return newProblem(42, code, "当前版本已停用，请执行 laicai-cli update。更新不需要登录。")
		}
	case http.StatusPaymentRequired:
		// 402 is provider-specific. Do not assert that the user owes money.
		return newProblem(6, "PAYMENT_REQUIRED", "服务返回 HTTP 402，已停止请求。请管理员核对网关、套餐或额度，不要重复登录或自动重试。").withRecovery(res.StatusCode, "contact_admin", 0)
	case http.StatusTooManyRequests:
		return waitProblem(res, "RATE_LIMITED", "请求频率超限", 60)
	case http.StatusServiceUnavailable:
		switch code {
		case "AI_SHARE_CIRCUIT_OPEN":
			return newProblem(6, code, "经营 BI 已暂停外部查询，请管理员确认恢复后再查。").withRecovery(res.StatusCode, "contact_admin", 0)
		case "AI_SHARE_CONFIG_MISSING", "CLI_PAIR_UNAVAILABLE":
			return newProblem(6, code, "服务尚未完成配置，请管理员核对正式环境。重新登录不能解决配置问题。").withRecovery(res.StatusCode, "contact_admin", 0)
		case "CLI_DEVICE_UNAVAILABLE":
			return waitProblem(res, code, "设备码服务暂时不可用", 5)
		case "BI_QUERY_BUSY":
			return waitProblem(res, code, "经营查询队列繁忙", 2)
		}
		return waitProblem(res, "BI_UNAVAILABLE", "经营 BI 暂时不可用（HTTP 503）", 5)
	case http.StatusBadGateway, http.StatusGatewayTimeout, http.StatusRequestTimeout:
		return waitProblem(res, "BI_UNAVAILABLE", fmt.Sprintf("网关未能完成请求（HTTP %d）", res.StatusCode), 5)
	case http.StatusRequestEntityTooLarge:
		if code == "AI_SHARE_PAYLOAD_TOO_LARGE" {
			return newProblem(5, code, "结果过大，请缩短日期范围或减少所选门店。").withRecovery(res.StatusCode, "reduce_scope", 0)
		}
		return newProblem(5, "REQUEST_TOO_LARGE", "请求过大，请缩短日期范围或减少所选门店。").withRecovery(res.StatusCode, "reduce_scope", 0)
	case http.StatusBadRequest:
		if code == "BAD_REQUEST" || code == "INVALID_FILTERS" {
			return newProblem(2, code, "BI 拒绝了查询参数，请检查授权目录和日期范围。")
		}
	}
	if res.StatusCode == 401 || res.StatusCode == 403 {
		return newProblem(4, "ACCESS_UNCONFIRMED", "访问被拒绝，尚不能确认是网关还是业务权限。请运行 laicai-cli doctor --online。")
	}
	return newProblem(6, "BI_UNAVAILABLE", fmt.Sprintf("经营 BI 未能完成请求（HTTP %d），没有使用样例替代。", res.StatusCode)).withRecovery(res.StatusCode, "check_service", 0)
}

const maxPauseSeconds = 24 * 60 * 60

// Retry-After may be an integer number of seconds or an HTTP date. Round up
// partial seconds. No invalid, signed or past value should cause a tight loop.
func retryDelay(header http.Header, now time.Time, fallback int) int {
	values := header.Values("Retry-After")
	if len(values) != 1 {
		return fallback
	}
	s := strings.TrimSpace(values[0])
	if s != "" && strings.Trim(s, "0123456789") == "" {
		delay, err := strconv.ParseUint(s, 10, 31)
		if err != nil || delay > maxPauseSeconds {
			return maxPauseSeconds + 1
		}
		if delay > 0 {
			return int(delay)
		}
		return fallback
	}
	deadline, err := http.ParseTime(s)
	if err != nil {
		return fallback
	}
	if serverTime, err := http.ParseTime(header.Get("Date")); err == nil {
		now = serverTime
	}
	d := deadline.Sub(now)
	if d <= 0 {
		return fallback
	}
	if d > maxPauseSeconds*time.Second {
		return maxPauseSeconds + 1
	}
	return int((d + time.Second - 1) / time.Second)
}

func waitProblem(res *http.Response, code, reason string, fallback int) *Problem {
	seconds := retryDelay(res.Header, time.Now(), fallback)
	if seconds > maxPauseSeconds {
		return newProblem(6, code, reason+"，建议等待时间超过一天。请管理员确认服务状态，不要自动重试。").withRecovery(res.StatusCode, "contact_admin", 0)
	}
	return newProblem(6, code, fmt.Sprintf("%s，请至少等待 %d 秒后再试。", reason, seconds)).withRecovery(res.StatusCode, "wait", seconds)
}

func revocationUnconfirmed(err error) *Problem {
	p := newProblem(6, "REVOCATION_UNCONFIRMED", "未确认服务端撤销，未主动清除对应的本机凭据。临时会话仍会到期。请在经营 BI 的「来菜 CLI」页面核对并撤销授权。")
	if cause, ok := err.(*Problem); ok {
		p.Recovery = &Recovery{Action: "verify_revocation", Cause: cause.Code}
		if r := cause.Recovery; r != nil {
			p.Recovery.HTTPStatus = r.HTTPStatus
			p.Recovery.Stage = r.Stage
			p.Recovery.RetryAfterSeconds = r.RetryAfterSeconds
			p.Message += " " + cause.Message
		}
	}
	return p
}
