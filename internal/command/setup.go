package command

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/lxqy1234/laicai-cli/internal/install"
	"github.com/lxqy1234/laicai-cli/internal/release"
)

func showPlan(out io.Writer, p install.Plan) {
	if p.Status == "recovery" || p.Status == "recovered" {
		if p.Status == "recovery" {
			fmt.Fprintln(out, "检测到中断的安装。确认后在原 npx 命令末尾仅加 --recover，只恢复未完成的文件，不继续新安装。")
		} else {
			fmt.Fprintln(out, "已核对并恢复上次安装事务。请重新运行原命令。")
		}
		return
	}
	heading := map[string]string{"preview": "安装预览", "installed": "安装完成", "current": "已是当前版本", "available": "可用更新"}[p.Status]
	if p.Rollback && p.Status != "installed" {
		heading = "当前版本已撤回，确认后回退"
	}
	fmt.Fprintf(out, "%s  来菜 CLI %s · Skill %s\n", heading, p.Version, p.SkillsVersion)
	if p.Previous != "" && p.Previous != p.Version {
		fmt.Fprintln(out, "原版本  ", p.Previous)
	}
	if p.Notes != "" {
		fmt.Fprintf(out, "发布 #%d · %.1f MB  %s\n", p.Sequence, float64(p.Size)/1e6, p.Notes)
	}
	if p.Blocked && p.Status != "installed" {
		fmt.Fprintln(out, "当前版本已停用，请执行 laicai-cli update。更新无需登录。")
	}
	fmt.Fprintln(out, "程序入口  ", p.Entry)
	if len(p.Hosts) == 0 {
		fmt.Fprintln(out, "Skill     未选择 Agent 助手，仅安装程序")
	} else {
		fmt.Fprintln(out, "Skill     共享诊断、经营概览 · "+strings.Join(p.Hosts, "、"))
		for _, root := range p.Roots {
			fmt.Fprintln(out, "          "+root)
		}
	}
	if len(p.Legacy) > 0 {
		fmt.Fprintln(out, "旧版备份  "+strings.Join(p.Legacy, "、")+"（移出扫描目录，不读取旧凭据）")
	}
	if p.Backup != "" {
		fmt.Fprintln(out, "备份目录  "+p.Backup)
	}
	if p.Status == "installed" {
		if p.PathStatus == "current" {
			fmt.Fprintln(out, "PATH      当前终端可用")
		} else {
			fmt.Fprintln(out, "PATH      当前终端未指向此版本，请使用上方程序入口的完整路径。")
		}
		if len(p.Hosts) > 0 {
			fmt.Fprintln(out, "Agent 助手  待新会话验证。试问：我有权限查哪些门店和数据？")
		}
		fmt.Fprintln(out, "授权      未修改、未核验。使用 laicai-cli auth status 查看。")
	}
}

func setupError(w io.Writer, err error) int {
	if errors.Is(err, release.ErrNetwork) {
		return fail(w, 6, "DOWNLOAD_FAILED", err.Error())
	}
	code := "INSTALL_FAILED"
	switch {
	case errors.Is(err, install.ErrInterrupted):
		code = "RECOVERY_REQUIRED"
	case errors.Is(err, install.ErrNoRecovery):
		code = "NO_RECOVERY_PENDING"
	case errors.Is(err, install.ErrBusy):
		code = "INSTALL_BUSY"
	case errors.Is(err, install.ErrConflict):
		code = "INSTALL_CONFLICT"
	case errors.Is(err, install.ErrMigration):
		code = "MIGRATION_REQUIRED"
	case errors.Is(err, install.ErrConfirm):
		code = "CONFIRMATION_REQUIRED"
	case errors.Is(err, install.ErrUnmanaged):
		code = "INSTALL_REQUIRED"
	case errors.Is(err, install.ErrIntegrity), errors.Is(err, release.ErrSize):
		code = "INTEGRITY_FAILED"
	case errors.Is(err, release.ErrPin):
		code = "RELEASE_KEY_MISSING"
	case errors.Is(err, release.ErrInvalid), errors.Is(err, release.ErrStale):
		code = "INVALID_RELEASE"
	case errors.Is(err, release.ErrPlatform):
		code = "UNSUPPORTED_PLATFORM"
	}
	return fail(w, 1, code, err.Error())
}

func setup(ctx context.Context, source install.Source, o options, out, errOut io.Writer) int {
	req := install.Request{Action: o.command, Agents: o.agents(), Preview: o.dryRun, Check: o.check, Migrate: o.migrate, Recover: o.recover}
	req.Confirm = func(p install.Plan) bool {
		if o.yes {
			return true
		}
		// Keep stderr a single JSON error for agents and redirected commands.
		// /dev/null is also a character device, but cannot accept consent.
		terminal, ok := errOut.(*os.File)
		if !ok {
			return false
		}
		input, e1 := os.Stdin.Stat()
		output, e2 := terminal.Stat()
		null, e3 := os.Stat(os.DevNull)
		if e1 != nil || e2 != nil || input.Mode()&os.ModeCharDevice == 0 || output.Mode()&os.ModeCharDevice == 0 ||
			e3 == nil && (os.SameFile(input, null) || os.SameFile(output, null)) {
			return false
		}
		showPlan(errOut, p)
		fmt.Fprint(errOut, "确认执行？[y/N] ")
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		answer := strings.ToLower(strings.TrimSpace(line))
		return answer == "y" || answer == "yes"
	}
	p, err := install.Run(ctx, req, source)
	if err != nil {
		return setupError(errOut, err)
	}
	code := display(out, o.format, p)
	if code == 0 && o.check && p.Blocked {
		return 42
	}
	return code
}
