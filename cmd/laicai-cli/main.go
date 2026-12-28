// Command laicai-cli runs the standalone desktop client.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"

	"github.com/lxqy1234/laicai-cli/internal/command"
	"github.com/lxqy1234/laicai-cli/internal/desktop"
	"github.com/lxqy1234/laicai-cli/internal/install"
)

func main() {
	if handled, code := desktop.SessionHelper(); handled {
		os.Exit(code)
	}
	if len(os.Args) == 2 && os.Args[1] == install.InspectArg {
		b, err := install.LocalBundle()
		if err != nil || json.NewEncoder(os.Stdout).Encode(b) != nil {
			os.Exit(1)
		}
		return
	}
	if handled, code, err := install.Dispatch(); handled {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(code)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := command.RunContext(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
