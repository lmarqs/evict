package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alexrios/evict/config"
)

// needConfig holds the commands that work on what the configuration lists.
var needConfig = map[string]func(args ...string) int{
	"status":       func(args ...string) int { return cmdStatus(args) },
	"run":          func(args ...string) int { return cmdRun(args) },
	"run dry":      func(args ...string) int { return cmdRun(append(args, "--dry-run")) },
	"doctor":       func(args ...string) int { return cmdDoctor(args) },
	"doctor --fix": func(args ...string) int { return cmdDoctor(append(args, "--fix")) },
	"tui":          func(args ...string) int { return cmdTUI(args) },
	"daemon":       func(args ...string) int { return cmdDaemon(args) },
	"daemon run":   func(args ...string) int { return cmdDaemon(append([]string{"run"}, args...)) },
}

func TestCommandsStopWithoutAConfiguration(t *testing.T) {
	for name, command := range needConfig {
		t.Run(name, func(t *testing.T) {
			home := newHome(t)
			old := filepath.Join(home, ".npm", "old")
			writeFile(t, old, "x", 0o644)
			code, stdout, stderr := capture(t, func() int { return command() })
			if code != 1 || stdout != "" || !strings.Contains(stderr, config.DefaultPath()) || !strings.Contains(stderr, "evict init") {
				t.Errorf("exit %d, want 1 and an error that names %s and evict init: %s%s", code, config.DefaultPath(), stdout, stderr)
			}
			if left, err := os.ReadDir(home); err != nil || len(left) != 1 {
				t.Errorf("%v, %v in the home directory, want only .npm", left, err)
			}
			if _, err := os.Stat(old); err != nil {
				t.Error(err)
			}

			missing := filepath.Join(home, "missing.toml")
			if code, out := combinedOutput(t, func() int { return command("--config", missing) }); code != 1 || !strings.Contains(out, missing) {
				t.Errorf("--config: exit %d, want 1 and an error that names %s: %s", code, missing, out)
			}
		})
	}
}

func TestCommandsRefuseAConfiguration(t *testing.T) {
	for name, tc := range map[string]struct {
		config string
		want   []string
	}{
		"overlap":   {"[[target]]\nname = \"one\"\npath = \"HOME/a\"\n[[target]]\nname = \"two\"\npath = \"~/a/b\"\n", []string{`"one"`, `"two"`, "overlaps"}},
		"duplicate": {"[[target]]\nname = \"one\"\npath = \"/a\"\n[[target]]\nname = \"one\"\npath = \"/b\"\n", []string{`"one"`, "twice"}},
		"mode":      {"mode = \"merge\"\n[[target]]\nname = \"go-build\"\nmax_size = \"5GiB\"\n", []string{"[mode]", "evict init"}},
		"no path":   {"[[target]]\nname = \"go-build\"\nmax_size = \"5GiB\"\n", []string{`"go-build"`, `"path"`, "evict init"}},
	} {
		for command, run := range needConfig {
			home := newHome(t)
			writeFile(t, config.DefaultPath(), strings.ReplaceAll(tc.config, "HOME", home), 0o644)
			code, out := combinedOutput(t, func() int { return run() })
			if code != 1 {
				t.Errorf("%s, %s: exit %d, want 1: %s", name, command, code, out)
			}
			for _, want := range append(tc.want, config.DefaultPath()) {
				if !strings.Contains(out, want) {
					t.Errorf("%s, %s: no %s in %s", name, command, want, out)
				}
			}
		}
	}
}

func TestDaemonStatusAndStopNeedNoConfiguration(t *testing.T) {
	newHome(t)
	for _, sub := range []string{"status", "stop"} {
		if _, out := combinedOutput(t, func() int { return cmdDaemon([]string{sub}) }); strings.Contains(out, "evict init") {
			t.Errorf("%s asks for a configuration: %s", sub, out)
		}
	}
}

func TestCommandsLoadTheFileOfInit(t *testing.T) {
	home := newHome(t)
	writeFile(t, filepath.Join(home, ".npm", "file"), strings.Repeat("x", 100), 0o644)
	if code, out := combinedOutput(t, func() int { return cmdInit(nil) }); code != 0 {
		t.Fatalf("init: exit %d: %s", code, out)
	}
	for name, run := range map[string]func() int{
		"status":        func() int { return cmdStatus(nil) },
		"run --dry-run": func() int { return cmdRun([]string{"--dry-run"}) },
	} {
		if code, out := combinedOutput(t, run); code != 0 || !strings.Contains(out, "npm") {
			t.Errorf("%s: exit %d, want 0 and npm: %s", name, code, out)
		}
	}
	// The machine decides whether doctor warns about Docker or journald.
	if _, out := combinedOutput(t, func() int { return cmdDoctor(nil) }); !strings.Contains(out, "cache:npm") {
		t.Errorf("doctor: no cache:npm in %s", out)
	}
}

// Before the upgrade, the environment alone made evict delete in any directory it named.
func TestRunIgnoresCachesOfTheEnvironment(t *testing.T) {
	home := newHome(t)
	listed, unlisted := filepath.Join(home, "listed", "x"), filepath.Join(home, "Documents", "x")
	for _, file := range []string{listed, unlisted} {
		writeFile(t, file, "x", 0o644)
	}
	t.Setenv("GOCACHE", filepath.Dir(unlisted))
	writeFile(t, config.DefaultPath(), fmt.Sprintf("[[target]]\nname = \"only\"\npath = %q\n", filepath.Dir(listed)), 0o644)
	if code, out := combinedOutput(t, func() int { return cmdRun([]string{"--dry-run"}) }); code != 0 || !strings.Contains(out, "only") || strings.Contains(out, "go-build") {
		t.Errorf("exit %d, want 0 and only the listed cache: %s", code, out)
	}
}
