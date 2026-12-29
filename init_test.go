package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alexrios/evict/config"
)

// newHome returns an empty home directory. The environment names no cache or configuration outside it.
func newHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, name := range []string{
		"XDG_CACHE_HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "GOCACHE", "GOMODCACHE", "GOPATH", "UV_CACHE_DIR", "ZIG_GLOBAL_CACHE_DIR",
	} {
		t.Setenv(name, "")
	}
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(home, "run"))
	return home
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestInitWritesCachesThatDoNotExistYet(t *testing.T) {
	home := newHome(t)
	code, stdout, stderr := capture(t, func() int { return cmdInit(nil) })
	path := config.DefaultPath()
	if code != 0 || !strings.Contains(stdout, path) || stderr != "" {
		t.Fatalf("exit %d, want 0 and the path %s: %s%s", code, path, stdout, stderr)
	}
	written := readFile(t, path)
	for _, want := range []string{`path = "` + home + `/.npm"`, `path = "` + home + `/go/pkg/mod"`, `name = "docker"`} {
		if !strings.Contains(written, want) {
			t.Errorf("no %s in\n%s", want, written)
		}
	}
}

func TestInitKeepsAnExistingFile(t *testing.T) {
	home := newHome(t)
	for name, tc := range map[string]struct {
		path string
		args []string
	}{
		"default path": {config.DefaultPath(), nil},
		"--config":     {filepath.Join(home, "other", "evict.toml"), []string{"--config", filepath.Join(home, "other", "evict.toml")}},
	} {
		t.Run(name, func(t *testing.T) {
			writeFile(t, tc.path, "# mine\n", 0o644)
			code, out := combinedOutput(t, func() int { return cmdInit(tc.args) })
			if code != 1 || !strings.Contains(out, tc.path+" already exists") || !strings.Contains(out, "--force") {
				t.Errorf("exit %d, want 1 and what to do: %s", code, out)
			}
			if got := readFile(t, tc.path); got != "# mine\n" {
				t.Errorf("the file changed to %s", got)
			}

			code, out = combinedOutput(t, func() int { return cmdInit(append(tc.args, "--force")) })
			if got := readFile(t, tc.path); code != 0 || !strings.Contains(got, "[[target]]\n") || strings.Contains(got, "# mine") {
				t.Errorf("--force: exit %d, want 0 and a new file: %s%s", code, out, got)
			}
		})
	}
}

func TestInitWritesTheGivenPaths(t *testing.T) {
	for _, dir := range []string{"off", "HOME/a/../b", "HOME", "HOME/.npm/go"} {
		home := newHome(t)
		dir = strings.ReplaceAll(dir, "HOME", home)
		t.Setenv("GOCACHE", dir)
		code, out := combinedOutput(t, func() int { return cmdInit(nil) })
		if code != 0 {
			t.Errorf("%s: exit %d, want 0: %s", dir, code, out)
			continue
		}
		if written := readFile(t, config.DefaultPath()); !strings.Contains(written, "name = \"go-build\"\npath = \""+dir+"\"\n") {
			t.Errorf("no path %s in\n%s", dir, written)
		}
		if code, out := combinedOutput(t, func() int { return cmdRun([]string{"--dry-run"}) }); code != 0 {
			t.Errorf("%s: run --dry-run exits %d, want 0: %s", dir, code, out)
		}
	}
}

func TestInitWritesNothingForAPathThatTOMLCannotHold(t *testing.T) {
	home := newHome(t)
	t.Setenv("GOCACHE", "/a/\xff")
	code, out := combinedOutput(t, func() int { return cmdInit(nil) })
	if code != 1 || !strings.Contains(out, `target "go-build" path: "/a/\xff" is not valid UTF-8`) {
		t.Errorf("exit %d, want 1 and the path: %s", code, out)
	}
	if left, err := os.ReadDir(home); err != nil || len(left) != 0 {
		t.Errorf("%v, %v in the home directory, want nothing", left, err)
	}

	writeFile(t, config.DefaultPath(), "# mine\n", 0o644)
	if code := cmdInit([]string{"--force"}); code != 1 || readFile(t, config.DefaultPath()) != "# mine\n" {
		t.Errorf("--force: exit %d, want 1 and the old file", code)
	}
}
