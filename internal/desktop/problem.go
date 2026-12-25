package desktop

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
)

// Problem contains only application-authored messages. Never surface HTTP bodies,
// database exceptions, Keychain errors, or the command line of a failed launcher.
type Problem struct {
	Exit    int
	Code    string
	Message string
}

func (p *Problem) Error() string { return p.Message }

var (
	needsLogin   = &Problem{3, "LOGIN_REQUIRED", "请先运行 laicai-cli auth login，在浏览器确认授权。"}
	badResponse  = &Problem{6, "INVALID_RESPONSE", "经营 BI 响应不符合协议，未使用返回数据。"}
	storageError = &Problem{1, "KEYRING_UNAVAILABLE", "无法读写系统凭据库。请解锁后重试，不要把密钥写入文件或传给 AI。"}
	lostResponse = &Problem{6, "NETWORK_ERROR", "未收到经营 BI 的有效响应，请检查网络后重试。"}
	stale        = &Problem{3, "PAIR_EXPIRED", "配对已失效。请运行 laicai-cli auth login 重新确认。"}
	invalidPair  = &Problem{3, "PAIR_INVALID", "无法验证签发端、配对号或有效期，未保存本次回传。"}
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
		if code == "SHARE_INVALID" || code == "SHARE_EXPIRED" || code == "SHARE_REVOKED" {
			return &Problem{3, code, "个人凭证无效、到期或已撤销。请运行 laicai-cli auth login。"}
		}
	case http.StatusGone:
		if code == "CLI_PAIR_EXPIRED" {
			return stale
		}
	case http.StatusConflict:
		if code == "CLI_PAIR_CONFLICT" {
			return &Problem{3, code, "原授权已经改变，未执行替换。请重新核对账号后登录。"}
		}
	case http.StatusForbidden:
		switch code {
		case "CLI_DISABLED", "DATASET_FORBIDDEN", "SCOPE_FORBIDDEN", "DYNAMIC_QUERY_DISABLED":
			return &Problem{4, code, "当前账号未获准使用 CLI、该数据集或所选门店。请在经营 BI 核对权限。"}
		case "CLI_VERSION_UNSUPPORTED":
			return &Problem{42, code, "当前版本已停用，请执行 laicai-cli update。更新不需要登录。"}
		}
	case http.StatusServiceUnavailable:
		if code == "AI_SHARE_CIRCUIT_OPEN" {
			return &Problem{6, code, "经营 BI 已暂停外部查询，请稍后再试。"}
		}
	case http.StatusRequestEntityTooLarge:
		if code == "AI_SHARE_PAYLOAD_TOO_LARGE" {
			return &Problem{5, code, "结果过大，请缩短日期范围或减少所选门店。"}
		}
	case http.StatusBadRequest:
		if code == "BAD_REQUEST" || code == "INVALID_FILTERS" {
			return &Problem{2, code, "BI 拒绝了查询参数，请检查授权目录和日期范围。"}
		}
	}
	if res.StatusCode == http.StatusTooManyRequests || code == "BI_QUERY_BUSY" {
		message := "调用过于频繁或 BI 查询繁忙，请稍后重试。"
		if seconds, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && seconds > 0 && seconds <= 86400 {
			message = fmt.Sprintf("调用过于频繁或 BI 查询繁忙，请等待 %d 秒后再试。", seconds)
		}
		return &Problem{6, "RATE_LIMITED", message}
	}
	if res.StatusCode == 401 || res.StatusCode == 403 {
		return &Problem{4, "ACCESS_UNCONFIRMED", "访问被拒绝，尚不能确认是网关还是业务权限。请运行 laicai-cli doctor --online。"}
	}
	return &Problem{6, "BI_UNAVAILABLE", fmt.Sprintf("经营 BI 未能完成请求（HTTP %d），没有使用样例替代。", res.StatusCode)}
}
