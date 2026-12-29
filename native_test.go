package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alexrios/evict/paths"
)

// badDirs returns paths that no native command may start for, by what is wrong with them.
func badDirs(t *testing.T, f runFixture) map[string]string {
	t.Helper()
	t.Chdir(f.dir)
	home := filepath.Join(f.dir, "home")
	writeFile(t, filepath.Join(home, "notes"), "0123456789", 0o644)
	loop := filepath.Join(f.dir, "loop")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(f.dir, "dangling")
	if err := os.Symlink(filepath.Join(f.dir, "missing"), dangling); err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		"home":          home,
		"parent":        f.dir,
		"relative":      "tidy",
		"dot-dot":       f.dir + "/fail/../tidy",
		"file":          filepath.Join(f.dir, "not-a-dir"),
		"loop":          loop,
		"dangling":      dangling,
		"dangling/":     dangling + "/",
		"below-a-file":  filepath.Join(f.dir, "not-a-dir", "x"),
		"relative-file": "not-a-dir",
	}
}

// nativeConfig writes a configuration with one target per directory, each limited to maxSize, that runs command.
func nativeConfig(t *testing.T, f runFixture, maxSize, command string, dirs ...string) string {
	t.Helper()
	var config strings.Builder
	config.WriteString("")
	for i, dir := range dirs {
		fmt.Fprintf(&config, "[[target]]\nname = \"t%d\"\npath = %q\nmax_size = %q\nprune_cmd = [%q]\n", i, dir, maxSize, command)
	}
	for _, check := range []string{"journald", "docker"} {
		fmt.Fprintf(&config, "[[check]]\nname = %q\ntype = %q\nenabled = false\n", check, check)
	}
	path := filepath.Join(f.dir, "native.toml")
	writeFile(t, path, config.String(), 0o644)
	return path
}

// countStarts makes the command "count" leave a line in the returned file each time it starts.
func countStarts(t *testing.T, f runFixture) (starts func() int) {
	t.Helper()
	log := filepath.Join(f.dir, "bin", "starts")
	writeFile(t, filepath.Join(f.dir, "bin", "count"), "#!/bin/sh\necho started >> "+log+"\n", 0o755)
	return func() int {
		data, err := os.ReadFile(log)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return strings.Count(string(data), "\n")
	}
}

func TestRunStartsNoCommandForABadDirectory(t *testing.T) {
	f := newRunFixture(t)
	starts := countStarts(t, f)
	for name, dir := range badDirs(t, f) {
		for _, command := range []string{"count", "not-installed"} {
			config := nativeConfig(t, f, "1B", command, dir)
			for _, args := range [][]string{{"--dry-run"}, nil} {
				code, out := combinedOutput(t, func() int { return cmdRun(append(args, "--config", config)) })
				if code != 1 || !strings.Contains(out, "[WARN] t0") || strings.Contains(out, "[RUN]") || strings.Contains(out, "[DRY]") {
					t.Errorf("%s, %s %q: exit %d, want 1 and only an error: %s", name, command, args, code, out)
				}
			}
		}
	}
	if n := starts(); n != 0 {
		t.Errorf("the command started %d times", n)
	}
}

func TestDoctorFixStartsNoCommandForABadDirectory(t *testing.T) {
	f := newRunFixture(t)
	starts := countStarts(t, f)
	for name, dir := range badDirs(t, f) {
		for _, maxSize := range []string{"1B", "1GiB"} { // over the limit, and under it, where doctor has no warning
			config := nativeConfig(t, f, maxSize, "count", dir)
			_, runOut := combinedOutput(t, func() int { return cmdRun([]string{"--dry-run", "--config", config}) })
			_, runError, _ := strings.Cut(strings.SplitN(runOut, "\n", 2)[0], "[WARN] t0         ")
			code, out := combinedOutput(t, func() int { return cmdDoctor([]string{"--fix", "--config", config}) })
			if code != 1 || runError == "" || !strings.Contains(out, "[FAIL] cache:t0       "+runError+"\n") || !strings.Contains(out, "1 of 1 fix(es) failed.") {
				t.Errorf("%s, %s: exit %d, want 1 and only the failure %q: %s", name, maxSize, code, runError, out)
			}
			code, stdout, stderr := capture(t, func() int { return cmdDoctor([]string{"--fix", "--json", "--config", config}) })
			if code != 1 || !strings.Contains(stdout, `"ok":false,"error":"`) || !strings.Contains(stdout, `"failed":1,"executed":0`) {
				t.Errorf("%s, %s: exit %d, want 1 and one failure in the JSON: %s%s", name, maxSize, code, stdout, stderr)
			}
		}
	}
	if n := starts(); n != 0 {
		t.Errorf("the command started %d times", n)
	}
}

func TestDoctorFixGoesOnAfterABadDirectory(t *testing.T) {
	f := newRunFixture(t)
	starts := countStarts(t, f)
	home, good := filepath.Join(f.dir, "home"), filepath.Join(f.dir, "tidy")
	writeFile(t, filepath.Join(home, "notes"), "0123456789", 0o644)
	for _, dirs := range [][]string{{home, good}, {good, home}} {
		before := starts()
		config := nativeConfig(t, f, "1B", "count", dirs...)
		code, out := combinedOutput(t, func() int { return cmdDoctor([]string{"--fix", "--config", config}) })
		if code != 1 || !strings.Contains(out, "refused: ") || !strings.Contains(out, "1 of 2 fix(es) failed.") {
			t.Errorf("%q: exit %d, want 1 and one refusal: %s", dirs, code, out)
		}
		if n := starts() - before; n != 1 {
			t.Errorf("%q: the command started %d times, want once for %s", dirs, n, good)
		}
	}
}

func TestNativeCommandStartsBehindALink(t *testing.T) {
	f := newRunFixture(t)
	starts := countStarts(t, f)
	link := filepath.Join(f.dir, "link")
	if err := os.Symlink(filepath.Join(f.dir, "tidy"), link); err != nil {
		t.Fatal(err)
	}
	config := nativeConfig(t, f, "1B", "count", link)
	for i, command := range []func() int{
		func() int { return cmdRun([]string{"--config", config}) },
		func() int { return cmdDoctor([]string{"--fix", "--config", config}) },
	} {
		if code, out := combinedOutput(t, command); code != 0 || starts() != i+1 {
			t.Errorf("command %d: exit %d, want 0 and one start: %s", i, code, out)
		}
	}
}

func TestMissingDirectoriesAreSkipped(t *testing.T) {
	f := newRunFixture(t)
	starts := countStarts(t, f)
	missing, dangling := filepath.Join(f.dir, "missing"), filepath.Join(f.dir, "dangling")
	if err := os.Symlink(missing, dangling); err != nil {
		t.Fatal(err)
	}
	files := filepath.Join(f.dir, "files.toml")
	writeFile(t, files, fmt.Sprintf("[[target]]\nname = \"t0\"\npath = %q\nmax_size = \"1B\"\n", dangling), 0o644)
	for name, config := range map[string]string{
		"native, missing":    nativeConfig(t, f, "1B", "count", missing),
		"files, broken link": files,
	} {
		for command, run := range map[string]func() int{
			"run":    func() int { return cmdRun([]string{"--config", config}) },
			"doctor": func() int { return cmdDoctor([]string{"--fix", "--config", config}) },
		} {
			if code, out := combinedOutput(t, run); code != 0 || strings.Contains(out, "t0") {
				t.Errorf("%s, %s: exit %d, want 0 and nothing about it: %s", name, command, code, out)
			}
		}
	}
	if n := starts(); n != 0 {
		t.Errorf("the command started %d times", n)
	}
}

func TestPathCheck(t *testing.T) {
	f := newRunFixture(t)
	missing, dangling := filepath.Join(f.dir, "missing"), filepath.Join(f.dir, "dangling")
	if err := os.Symlink(missing, dangling); err != nil {
		t.Fatal(err)
	}
	native := paths.Target{Dir: dangling, PruneCmd: []string{"tidy"}, IsDirOnly: true}
	if err := pathCheck()(native); err == nil || err.Error() != "broken link: "+dangling {
		t.Errorf("got %v, want a broken link", err)
	}
	native.Dir = missing
	if err := pathCheck()(native); err != nil {
		t.Errorf("got %v for a missing path", err)
	}
}

// The first fix makes the second target lead to the home directory.
func TestDoctorFixChecksAPathRightBeforeItsCommand(t *testing.T) {
	for _, second := range []string{"count", "swap"} {
		t.Run(second, func(t *testing.T) {
			f := newRunFixture(t)
			starts := countStarts(t, f)
			dir := filepath.Join(f.dir, "fail")
			swaps := filepath.Join(f.dir, "bin", "swaps")
			writeFile(t, filepath.Join(f.dir, "home", "notes"), "0123456789", 0o644)
			writeFile(t, filepath.Join(f.dir, "bin", "swap"), fmt.Sprintf(
				"#!/bin/sh\necho swap >> %s\n/bin/mv %s %s.old\n/bin/ln -s %s %s\n",
				swaps, dir, dir, filepath.Join(f.dir, "home"), dir), 0o755)
			config := filepath.Join(f.dir, "swap.toml")
			writeFile(t, config, fmt.Sprintf(`
[[target]]
name = "t0"
path = %q
max_size = "1B"
prune_cmd = ["swap"]
[[target]]
name = "t1"
path = %q
max_size = "1B"
prune_cmd = [%q]
`, filepath.Join(f.dir, "tidy"), dir, second), 0o644)

			code, out := combinedOutput(t, func() int { return cmdDoctor([]string{"--fix", "--config", config}) })
			if code != 1 || strings.Count(out, "cache:t1") != 1 || !strings.Contains(out, "[FAIL] cache:t1       refused: ") {
				t.Errorf("exit %d, want 1 and one refusal of t1: %s", code, out)
			}
			if swapped, err := os.ReadFile(swaps); err != nil || string(swapped) != "swap\n" || starts() != 0 {
				t.Errorf("swap ran %q (%v) and count %d times, want only the first command, once", swapped, err, starts())
			}
		})
	}
}

func TestPrintedCommandsCanBePasted(t *testing.T) {
	f := newRunFixture(t)
	path := filepath.Join(f.dir, "quoted.toml")
	writeFile(t, path, fmt.Sprintf("[[target]]\nname = \"t\"\npath = %q\nmax_size = \"1B\"\nprune_cmd = [\"tidy\", \"$HOME ~\"]\n",
		filepath.Join(f.dir, "tidy")), 0o644)
	for _, tc := range []struct {
		name  string
		run   func() int
		code  int
		wants string
	}{
		{"doctor", func() int { return cmdDoctor([]string{"--config", path}) }, 1, "-> run: tidy '$HOME ~'\n"},
		{"run --dry-run", func() int { return cmdRun([]string{"--dry-run", "--config", path}) }, 0, "would run: tidy '$HOME ~'\n"},
		{"run", func() int { return cmdRun([]string{"--config", path}) }, 0, "[RUN]  t          tidy '$HOME ~'\n"},
		{"doctor --fix", func() int { return cmdDoctor([]string{"--fix", "--config", path}) }, 0, "cache:t        tidy '$HOME ~'\n"},
	} {
		if code, out := combinedOutput(t, tc.run); code != tc.code || !strings.Contains(out, tc.wants) {
			t.Errorf("%s: exit %d, want %d and %q: %s", tc.name, code, tc.code, tc.wants, out)
		}
	}
}
