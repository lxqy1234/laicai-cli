//go:build !windows

package desktop

import (
	"os/exec"
	"runtime"
	"time"
)

func interactiveSession() bool { return true }

func openBrowser(target string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("/usr/bin/open", target).Run()
	default:
		// Some desktop handlers keep xdg-open alive until the tab closes.
		cmd := exec.Command("xdg-open", target)
		if err := cmd.Start(); err != nil {
			return err
		}
		ended := make(chan error, 1)
		go func() { ended <- cmd.Wait() }()
		select {
		case err := <-ended:
			return err
		case <-time.After(1500 * time.Millisecond):
			return nil
		}
	}
}
