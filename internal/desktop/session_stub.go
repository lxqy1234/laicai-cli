//go:build !linux

package desktop

// SessionHelper is available only on Linux, never on other platforms.
func SessionHelper() (bool, int) { return false, 0 }
