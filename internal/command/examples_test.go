package command

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Run offline examples verbatim. Validate live command syntax with --help or
// --dry-run; documentation must never initiate login, logout or data access.
func TestDocumentedExamples(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", "")
	root := filepath.Join("..", "..")
	files, err := filepath.Glob(filepath.Join(root, "skills", "laicai-*", "SKILL.md"))
	if err != nil || len(files) == 0 {
		t.Fatalf("Skill sources: %v", err)
	}
	files = append(files, filepath.Join(root, "README.md"))
	commands := regexp.MustCompile("(?m)(?:^(?:\\./bin/)?|`)laicai-cli ([^`\\r\\n]+)")
	offline, live := 0, 0
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range commands.FindAllStringSubmatch(string(data), -1) {
			args := strings.Fields(match[1])
			opts, err := parse(args)
			if err != nil {
				t.Fatalf("%s: %v", file, err)
			}
			switch {
			case !opts.demo && !opts.dryRun && !opts.help && (opts.query() || opts.schema()):
				args = append(args, "--dry-run")
				live++
			case !opts.help && (opts.setup() || opts.online || opts.command == "whoami" || opts.command == "auth login" || opts.command == "auth logout"):
				args = append(args, "--help")
				live++
			default:
				offline++
			}
			runOK(t, args...)
		}
	}
	if offline == 0 || live == 0 {
		t.Fatal("no runnable examples found")
	}
	entries, err := os.ReadDir(home)
	if err != nil || len(entries) != 0 {
		t.Fatalf("examples must be read-only: %v %v", entries, err)
	}
	t.Logf("ran %d offline CLI examples, validated %d live examples without network", offline, live)
}
