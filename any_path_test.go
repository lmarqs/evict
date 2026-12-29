package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Every path here leads to a temporary home directory or its parent, so nothing outside the fixture can go.
func TestAnyDirectoryIsTrimmed(t *testing.T) {
	keepHome := func(*testing.T, string) {}
	for name, tc := range map[string]struct {
		path    string // DIR is the temporary directory
		setHome func(t *testing.T, dir string)
	}{
		"home":              {"DIR/outer/home", keepHome},
		"tilde":             {"~", keepHome},
		"variable":          {"$HOME", keepHome},
		"parent of home":    {"DIR/outer", keepHome},
		"link to home":      {"DIR/link", keepHome},
		"relative":          {"outer/home", keepHome},
		"dot-dot":           {"DIR/outer/sub/../home", keepHome},
		"dot-dot, relative": {"outer/sub/../home/", keepHome},
		"relative HOME":     {"~", func(t *testing.T, _ string) { t.Setenv("HOME", "outer/home") }},
		"empty HOME":        {"DIR/outer/home", func(t *testing.T, _ string) { t.Setenv("HOME", "") }},
		"no HOME":           {"DIR/outer/home", func(*testing.T, string) { os.Unsetenv("HOME") }}, // the fixture's Setenv restores it
	} {
		for _, command := range []string{"", "count"} {
			t.Run(name+", command "+command, func(t *testing.T) {
				f := newRunFixture(t)
				t.Chdir(f.dir)
				starts := countStarts(t, f)
				home := filepath.Join(f.dir, "outer", "home")
				notes := filepath.Join(home, "notes")
				if err := os.MkdirAll(filepath.Join(f.dir, "outer", "sub"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(home, filepath.Join(f.dir, "link")); err != nil {
					t.Fatal(err)
				}
				t.Setenv("HOME", home)
				tc.setHome(t, f.dir)

				config := filepath.Join(f.dir, "one.toml")
				entry := fmt.Sprintf("[[target]]\nname = \"t0\"\npath = %q\nmax_size = \"1B\"\n", strings.ReplaceAll(tc.path, "DIR", f.dir))
				if command != "" {
					entry += fmt.Sprintf("prune_cmd = [%q]\n", command)
				}
				writeFile(t, config, entry, 0o644)

				for i, run := range []func() int{
					func() int { return cmdRun([]string{"--dry-run", "--config", config}) },
					func() int { return cmdRun([]string{"--config", config}) },
					func() int { return cmdDoctor([]string{"--fix", "--config", config}) },
				} {
					writeFile(t, notes, "0123456789", 0o644)
					old := time.Now().Add(-10 * time.Hour)
					if err := os.Chtimes(notes, old, old); err != nil {
						t.Fatal(err)
					}
					code, out := combinedOutput(t, run)
					if code != 0 || !strings.Contains(out, "t0") {
						t.Errorf("command %d: exit %d, want 0 and t0: %s", i, code, out)
					}
					_, err := os.Stat(notes)
					if trimmed := i > 0 && command == ""; os.IsNotExist(err) != trimmed {
						t.Errorf("command %d: stat %v, want the file gone: %v", i, err, trimmed)
					}
					if n := starts(); command != "" && n != i {
						t.Errorf("command %d: the prune_cmd started %d times so far, want %d", i, n, i)
					}
				}
			})
		}
	}
}

func TestEachEntryIsDoneInOrder(t *testing.T) {
	f := newRunFixture(t)
	config := filepath.Join(f.dir, "order.toml")
	writeFile(t, config, strings.ReplaceAll(`
[[target]]
name = "inner"
path = "DIR/files/sub"
min_age = "0"
max_size = "1000B"
[[target]]
name = "outer"
path = "DIR/files"
min_age = "0"
max_size = "1000B"
[[target]]
name = "inner"
path = "DIR/files/sub"
min_age = "0"
max_size = "1000B"
`, "DIR", f.dir), 0o644)
	code, out := combinedOutput(t, func() int { return cmdRun([]string{"--config", config}) })
	want := `[OK]   inner      reclaimed 1000 B (1 files, 2.0 KiB -> 1000 B)
[OK]   outer      reclaimed 2.0 KiB (2 files, 2.9 KiB -> 1000 B)
[OK]   inner      reclaimed 0 B (0 files, 0 B -> 0 B)
`
	if code != 0 || !strings.HasPrefix(out, want) {
		t.Errorf("exit %d, want 0 and\n%sgot\n%s", code, want, out)
	}
	if left := f.files(t); strings.Contains(left, "files/sub") || !strings.Contains(left, "files/newest") {
		t.Errorf("want only files/newest of the cache left: %s", left)
	}
}

func TestACacheThatCannotBeMeasuredIsAnError(t *testing.T) {
	f := newRunFixture(t)
	starts := countStarts(t, f)
	file, loop := filepath.Join(f.dir, "not-a-dir"), filepath.Join(f.dir, "loop")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]string{
		file:                     "not a directory: " + file,
		loop:                     "too many levels of symbolic links",
		filepath.Join(file, "x"): "not a directory",
	} {
		files := filepath.Join(f.dir, "files.toml")
		writeFile(t, files, fmt.Sprintf("[[target]]\nname = \"t0\"\npath = %q\nmax_size = \"1B\"\n", dir), 0o644)
		for _, config := range []string{files, nativeConfig(t, f, "1B", "count", dir)} {
			for name, run := range map[string]func() int{
				"run --dry-run": func() int { return cmdRun([]string{"--dry-run", "--config", config}) },
				"run":           func() int { return cmdRun([]string{"--config", config}) },
				"doctor --fix":  func() int { return cmdDoctor([]string{"--fix", "--config", config}) },
			} {
				if code, out := combinedOutput(t, run); code != 1 || !strings.Contains(out, want) {
					t.Errorf("%s, %s, %s: exit %d, want 1 and %q: %s", dir, filepath.Base(config), name, code, want, out)
				}
			}
		}
	}
	if n := starts(); n != 0 {
		t.Errorf("the command started %d times", n)
	}
}

func TestAnErrorNamesThePathOfTheCacheOnce(t *testing.T) {
	for name, tc := range map[string]string{
		"link loop":         "DIR/zz-loop",
		"file":              "DIR/zz-file",
		"file with a slash": "DIR/zz-file/",
		"path below a file": "DIR/zz-file/zz-x",
	} {
		t.Run(name, func(t *testing.T) {
			f := newRunFixture(t)
			loop := filepath.Join(f.dir, "zz-loop")
			if err := os.Symlink(loop, loop); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(f.dir, "zz-file"), "", 0o644)
			path := strings.ReplaceAll(tc, "DIR", f.dir)
			config := filepath.Join(f.dir, "one.toml")
			writeFile(t, config, fmt.Sprintf("[[target]]\nname = \"zz-target\"\npath = %q\nmax_size = \"1B\"\n", path), 0o644)

			for command, c := range map[string]struct {
				run  func() int
				code int
			}{
				"run":            {func() int { return cmdRun([]string{"--config", config}) }, 1},
				"run --dry-run":  {func() int { return cmdRun([]string{"--dry-run", "--config", config}) }, 1},
				"status --fresh": {func() int { return cmdStatus([]string{"--fresh", "--config", config}) }, 0},
				"doctor --fresh": {func() int { return cmdDoctor([]string{"--fresh", "--config", config}) }, 1},
				"doctor --fix":   {func() int { return cmdDoctor([]string{"--fix", "--config", config}) }, 1},
			} {
				code, out := combinedOutput(t, c.run)
				var lines []string
				for line := range strings.Lines(out) {
					if strings.Contains(line, "zz-target") {
						lines = append(lines, line)
					}
				}
				if code != c.code || len(lines) != 1 || strings.Count(lines[0], path) != 1 {
					t.Errorf("%s: exit %d, want %d and one line that names %s once: %s", command, code, c.code, path, out)
				}
			}
		})
	}
}
