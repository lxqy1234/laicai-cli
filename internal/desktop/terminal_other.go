//go:build !linux && !darwin && !windows

package desktop

import "os"

func isTerminal(*os.File) bool { return false }
