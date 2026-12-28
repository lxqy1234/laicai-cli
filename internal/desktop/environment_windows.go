package desktop

import (
	"os"

	"golang.org/x/sys/windows"
)

func interactiveSession() bool {
	var session uint32
	return windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session) == nil && session != 0
}

func isTerminal(file *os.File) bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(file.Fd()), &mode) == nil
}

// Pass the trusted HTTPS target as a single UTF-16 argument. ShellExecute
// uses the user's default browser without a command shell or PATH lookup.
func openBrowser(target string) error {
	address, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, nil, address, nil, nil, windows.SW_SHOWNORMAL)
}
