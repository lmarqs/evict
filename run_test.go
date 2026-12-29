package main

import (
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alexrios/evict/cache"
	"github.com/alexrios/evict/index"
)

var update = flag.Bool("update", false, "rewrite testdata/run from the current output")

// runFixture is a throwaway home whose PATH holds only stand-ins for the native commands.
type runFixture struct {
	dir    string
	config string
}

func newRunFixture(t *testing.T) runFixture {
	t.Helper()
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	bin := filepath.Join(dir, "bin")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(home, "run"))
	t.Setenv("PATH", bin)
	for name, script := range map[string]string{
		"go":   "echo \"go $*\"",
		"tidy": "echo \"tidy $*\"; echo note >&2",
		"fail": "exit 3",
	} {
		writeFile(t, filepath.Join(bin, name), "#!/bin/sh\n"+script+"\n", 0o755)
	}

	now := time.Now()
	for path, age := range map[string]time.Duration{
		"files/aged":       40 * 24 * time.Hour,
		"files/sub/older":  3 * time.Hour,
		"files/sub/newer":  2 * time.Hour,
		"files/newest":     time.Hour,
		"aged/old":         40 * 24 * time.Hour,
		"aged/new":         time.Hour,
		"under/kept":       time.Hour,
		"mod-over/x":       time.Hour,
		"mod-under/x":      time.Hour,
		"tidy/x":           time.Hour,
		"fail/x":           time.Hour,
		"no-binary/x":      time.Hour,
		"last-is-fine/new": time.Hour,
	} {
		full := filepath.Join(dir, path)
		writeFile(t, full, strings.Repeat("x", 1000), 0o644)
		if err := os.Chtimes(full, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(dir, "not-a-dir"), "x", 0o644)
	writeFile(t, filepath.Join(dir, "mod-not-a-dir"), "x", 0o644)

	config := `mode = "replace"
[[target]]
name = "files"
path = "DIR/files"
min_age = "0"
max_age = "30d"
max_size = "2000B"
[[target]]
name = "aged"
path = "DIR/aged"
max_age = "30d"
max_size = "1MiB"
[[target]]
name = "under"
path = "DIR/under"
max_size = "1MiB"
[[target]]
name = "missing"
path = "DIR/missing"
max_size = "1B"
[[target]]
name = "broken"
path = "DIR/not-a-dir"
max_size = "1B"
[[target]]
name = "mod-over"
path = "DIR/mod-over"
max_size = "10B"
prune_cmd = ["go", "clean", "-modcache"]
[[target]]
name = "mod-under"
path = "DIR/mod-under"
max_size = "1MiB"
prune_cmd = ["go", "clean", "-modcache"]
[[target]]
name = "mod-broken"
path = "DIR/mod-not-a-dir"
max_size = "1B"
prune_cmd = ["go", "clean", "-modcache"]
[[target]]
name = "tidy"
path = "DIR/tidy"
max_size = "1MiB"
prune_cmd = ["tidy", "--all"]
[[target]]
name = "fail"
path = "DIR/fail"
max_size = "1MiB"
prune_cmd = ["fail"]
[[target]]
name = "no-binary"
path = "DIR/no-binary"
prune_cmd = ["not-installed"]
[[target]]
name = "no-dir"
path = "DIR/no-dir"
prune_cmd = ["tidy"]
[[target]]
name = "relative"
path = "relative-dir"
[[target]]
name = "last"
path = "DIR/last-is-fine"
max_size = "1MiB"
`
	path := filepath.Join(dir, "config.toml")
	writeFile(t, path, strings.ReplaceAll(config, "DIR", dir), 0o644)
	return runFixture{dir: dir, config: path}
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

// combinedOutput sends stdout and stderr to one file, so that their order counts too.
func combinedOutput(t *testing.T, fn func() int) (int, string) {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	stdout, stderr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = f, f
	defer func() { os.Stdout, os.Stderr = stdout, stderr }()
	code := fn()
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return code, string(out)
}

// capture keeps stdout and stderr apart.
func capture(t *testing.T, fn func() int) (code int, stdout, stderr string) {
	t.Helper()
	dir := t.TempDir()
	outPath, errPath := filepath.Join(dir, "stdout"), filepath.Join(dir, "stderr")
	outFile, err := os.Create(outPath)
	if err != nil {
		t.Fatal(err)
	}
	defer outFile.Close()
	errFile, err := os.Create(errPath)
	if err != nil {
		t.Fatal(err)
	}
	defer errFile.Close()

	origOut, origErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = outFile, errFile
	defer func() { os.Stdout, os.Stderr = origOut, origErr }()
	code = fn()

	out, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	errOut, err := os.ReadFile(errPath)
	if err != nil {
		t.Fatal(err)
	}
	return code, string(out), string(errOut)
}

func (f runFixture) files(t *testing.T) string {
	t.Helper()
	var left []string
	err := filepath.WalkDir(f.dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(f.dir, path)
		if !d.IsDir() && !strings.HasPrefix(rel, "bin/") && !strings.HasPrefix(rel, "home/") {
			left = append(left, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(left, "\n") + "\n"
}

// TestRunOutput pins what `evict run` prints, exits with, leaves on disk and records in the index.
func TestRunOutput(t *testing.T) {
	for name, args := range map[string][]string{
		"run":              nil,
		"run-json":         {"--json"},
		"dry-run":          {"--dry-run"},
		"dry-run-json":     {"--dry-run", "--json"},
		"max-age-override": {"--dry-run", "--max-age", "90m"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRunFixture(t)
			// An index that knows every target shows which entries a run drops or rewrites.
			if code, out := combinedOutput(t, func() int { return cmdStatus([]string{"--json", "--config", f.config}) }); code != 0 {
				t.Fatalf("status exited %d: %s", code, out)
			}
			// No scan records a target that cannot be read, so only an entry put there shows that a run drops it.
			notADir := filepath.Join(f.dir, "not-a-dir")
			if err := index.UpdateTarget(index.DefaultIndexPath(), notADir, cache.ScanResult{Exists: true, TotalBytes: 1}, time.Now()); err != nil {
				t.Fatal(err)
			}

			run := func() int { return cmdRun(append(args, "--config", f.config)) }
			var got string
			if slices.Contains(args, "--json") {
				code, stdout, stderr := capture(t, run)
				got = fmt.Sprintf("exit %d\n--- stdout\n%s--- stderr\n%s", code, stdout, stderr)
			} else {
				code, out := combinedOutput(t, run)
				got = fmt.Sprintf("exit %d\n--- output\n%s", code, out)
			}
			got += fmt.Sprintf("--- files\n%s--- index\n%s", f.files(t), indexed(t))
			got = strings.ReplaceAll(got, f.dir, "DIR")

			golden := filepath.Join("testdata", "run", name+".txt")
			if *update {
				writeFile(t, golden, got, 0o644)
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("output differs from %s\ngot:\n%s\nwant:\n%s", golden, got, want)
			}
		})
	}
}

func TestRunRefusesHomeThroughALink(t *testing.T) {
	f := newRunFixture(t)
	home := filepath.Join(f.dir, "home")
	kept := []string{filepath.Join(home, "notes"), filepath.Join(home, "Documents", "letter")}
	for _, path := range kept {
		writeFile(t, path, "0123456789", 0o644)
	}
	link := filepath.Join(f.dir, "link")
	if err := os.Symlink(home, link); err != nil {
		t.Fatal(err)
	}

	targets := []string{link}
	// A file system that ignores case, as on macOS, has a second name for the same directory.
	otherCase := filepath.Join(f.dir, "HOME")
	if a, err := os.Stat(home); err != nil {
		t.Fatal(err)
	} else if b, err := os.Stat(otherCase); err == nil && os.SameFile(a, b) {
		targets = append(targets, otherCase)
	}

	for _, target := range targets {
		config := filepath.Join(f.dir, "home.toml")
		writeFile(t, config, fmt.Sprintf("mode = \"replace\"\n[[target]]\nname = \"home\"\npath = %q\nmax_size = \"1B\"\n", target), 0o644)
		code, out := combinedOutput(t, func() int { return cmdRun([]string{"--config", config}) })
		if code != 1 || !strings.Contains(out, "refused: ") {
			t.Errorf("%s: exit %d, want 1 and a refusal: %s", target, code, out)
		}
		for _, path := range kept {
			if _, err := os.Stat(path); err != nil {
				t.Errorf("%s: %v", target, err)
			}
		}
	}
}

// The kernel resolves home/link/.. to the parent of the link's target, and filepath.Clean to home.
func TestRunRefusesDotDotThroughALink(t *testing.T) {
	f := newRunFixture(t)
	home := filepath.Join(f.dir, "home")
	kept := filepath.Join(home, "notes")
	writeFile(t, kept, "0123456789", 0o644)
	if err := os.MkdirAll(filepath.Join(f.dir, "elsewhere", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(f.dir, "elsewhere", "sub"), filepath.Join(home, "link")); err != nil {
		t.Fatal(err)
	}

	config := filepath.Join(f.dir, "dotdot.toml")
	writeFile(t, config, fmt.Sprintf("mode = \"replace\"\n[[target]]\nname = \"x\"\npath = %q\nmin_age = \"0\"\nmax_size = \"1B\"\n", home+"/link/../"), 0o644)
	code, out := combinedOutput(t, func() int { return cmdRun([]string{"--config", config}) })
	if code != 1 || !strings.Contains(out, `contains ".."`) {
		t.Errorf("exit %d, want 1 and a refusal: %s", code, out)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Error(err)
	}
}

func TestRunBelowTheTilde(t *testing.T) {
	for path, refused := range map[string]bool{"~/link/../docs": true, "~/docs": false, "~//docs": false} {
		t.Run(path, func(t *testing.T) {
			f := newRunFixture(t)
			home := filepath.Join(f.dir, "home")
			file := filepath.Join(home, "docs", "letter")
			elsewhere := filepath.Join(f.dir, "elsewhere", "docs", "letter")
			writeFile(t, file, "0123456789", 0o644)
			writeFile(t, elsewhere, "0123456789", 0o644)
			if err := os.Mkdir(filepath.Join(f.dir, "elsewhere", "sub"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(f.dir, "elsewhere", "sub"), filepath.Join(home, "link")); err != nil {
				t.Fatal(err)
			}
			config := filepath.Join(f.dir, "tilde.toml")
			writeFile(t, config, fmt.Sprintf("mode = \"replace\"\n[[target]]\nname = \"x\"\npath = %q\nmin_age = \"0\"\nmax_size = \"1B\"\n", path), 0o644)

			code, out := combinedOutput(t, func() int { return cmdRun([]string{"--config", config}) })
			_, err := os.Stat(file)
			if refused && (code != 1 || !strings.Contains(out, `contains ".."`) || err != nil) {
				t.Errorf("exit %d, stat %v, want 1, a refusal and the file kept: %s", code, err, out)
			}
			if !refused && (code != 0 || !os.IsNotExist(err)) {
				t.Errorf("exit %d, stat %v, want 0 and the file gone: %s", code, err, out)
			}
			if _, err := os.Stat(elsewhere); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestRunWithoutAnAbsoluteHome(t *testing.T) {
	for name, tc := range map[string]struct {
		set   func(t *testing.T)
		error string
	}{
		"relative": {func(t *testing.T) { t.Setenv("HOME", "home") }, "refused: $HOME is not an absolute path"},
		"empty":    {func(t *testing.T) { t.Setenv("HOME", "") }, ""},
		"unset":    {func(t *testing.T) { os.Unsetenv("HOME") }, ""}, // the fixture's Setenv restores it
	} {
		t.Run(name, func(t *testing.T) {
			f := newRunFixture(t)
			t.Chdir(f.dir)
			dir := filepath.Join(f.dir, "home")
			file := filepath.Join(dir, "notes")
			writeFile(t, file, "0123456789", 0o644)
			config := filepath.Join(f.dir, "one.toml")
			writeFile(t, config, fmt.Sprintf("mode = \"replace\"\n[[target]]\nname = \"x\"\npath = %q\nmin_age = \"0\"\nmax_size = \"1B\"\n", dir), 0o644)

			tc.set(t)
			code, out := combinedOutput(t, func() int { return cmdRun([]string{"--config", config}) })
			_, err := os.Stat(file)
			if tc.error != "" && (code != 1 || !strings.Contains(out, tc.error) || err != nil) {
				t.Errorf("exit %d, stat %v, want 1, the file kept and %q: %s", code, err, tc.error, out)
			}
			if tc.error == "" && (code != 0 || !os.IsNotExist(err)) {
				t.Errorf("exit %d, stat %v, want 0 and the file gone: %s", code, err, out)
			}
		})
	}
}

func TestRunExitCode(t *testing.T) {
	for name, want := range map[string]int{"fail": 1, "tidy": 0} {
		t.Run(name, func(t *testing.T) {
			f := newRunFixture(t)
			config := filepath.Join(f.dir, "one.toml")
			writeFile(t, config, fmt.Sprintf("mode = \"replace\"\n[[target]]\nname = %q\npath = %q\nprune_cmd = [%q]\n",
				name, filepath.Join(f.dir, name), name), 0o644)
			if code, out := combinedOutput(t, func() int { return cmdRun([]string{"--config", config}) }); code != want {
				t.Errorf("exit %d, want %d: %s", code, want, out)
			}
		})
	}
}

func TestRunWithNothingToDoSucceeds(t *testing.T) {
	f := newRunFixture(t)
	config := filepath.Join(f.dir, "one.toml")
	writeFile(t, config, fmt.Sprintf("mode = \"replace\"\n[[target]]\nname = \"mod-under\"\npath = %q\nmax_size = \"1MiB\"\nprune_cmd = [\"go\", \"clean\", \"-modcache\"]\n",
		filepath.Join(f.dir, "mod-under")), 0o644)
	code, stdout, stderr := capture(t, func() int { return cmdRun([]string{"--dry-run", "--json", "--config", config}) })
	if code != 0 || !strings.Contains(stdout, `"results":[]`) {
		t.Errorf("exit %d, want 0 and no results: %s%s", code, stdout, stderr)
	}
}

func TestRunRejectsNegativeMaxAge(t *testing.T) {
	code := cmdRun([]string{"--max-age", "-1h"})
	if code != 2 {
		t.Fatalf("expected exit 2 for negative --max-age, got %d", code)
	}
}

func indexed(t *testing.T) string {
	t.Helper()
	store, err := index.Load(index.DefaultIndexPath())
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for _, dir := range slices.Sorted(maps.Keys(store.Entries)) {
		e := store.Entries[dir]
		fmt.Fprintf(&out, "%s exists=%v bytes=%d\n", dir, e.Exists, e.TotalBytes)
	}
	return out.String()
}
