package desktop

import (
	"os"
	"runtime"
	"strings"
)

// SSH can have a forwarded display, but the remote CLI's loopback is not
// the user's browser. Never copy an address, socket name or session ID.
func overSSH(getenv func(string) string) bool {
	return getenv("SSH_CONNECTION") != "" || getenv("SSH_CLIENT") != "" || getenv("SSH_TTY") != ""
}

func desktopAvailable(platform string, getenv func(string) string, interactive bool) bool {
	if !interactive || overSSH(getenv) {
		return false
	}
	switch platform {
	case "linux":
		return getenv("DISPLAY") != "" || getenv("WAYLAND_DISPLAY") != ""
	case "windows":
		return !strings.EqualFold(getenv("SESSIONNAME"), "Services")
	case "darwin":
		return true
	default:
		return false
	}
}

// This is a hint for choosing a login flow, not proof that a browser opens.
func hasDesktop() bool {
	return desktopAvailable(runtime.GOOS, os.Getenv, interactiveSession())
}

// Only the enum is reported, and only under the extended device notice.
func runtimeEnvironment() string {
	return environmentKind(runtime.GOOS, os.Getenv, hasDesktop(), func(path string) bool {
		_, err := os.Stat(path)
		return err == nil
	})
}

func environmentKind(platform string, getenv func(string) string, desktop bool, exists func(string) bool) string {
	switch {
	case overSSH(getenv):
		return "ssh"
	case platform == "linux" && (getenv("container") != "" || getenv("KUBERNETES_SERVICE_HOST") != "" ||
		exists("/.dockerenv") || exists("/run/.containerenv")):
		return "container"
	case desktop:
		return "desktop"
	default:
		return "headless"
	}
}
