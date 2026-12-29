package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alexrios/evict/paths"
)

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

func TestACommandWithoutAMaxSizeRunsEachTime(t *testing.T) {
	f := newRunFixture(t)
	starts := countStarts(t, f)
	dir := filepath.Join(f.dir, "tidy")
	config := filepath.Join(f.dir, "unlimited.toml")
	writeFile(t, config, fmt.Sprintf("[[target]]\nname = \"t0\"\npath = %q\nprune_cmd = [\"count\"]\n", dir), 0o644)
	run := func() int { return cmdRun([]string{"--config", config}) }
	for i := range 2 {
		if code, out := combinedOutput(t, run); code != 0 || !strings.Contains(out, "[RUN]  t0         count\n") || starts() != i+1 {
			t.Errorf("run %d: exit %d, want 0 and start %d: %s", i, code, i+1, out)
		}
	}
	target := paths.Target{Name: "t0", Dir: dir, PruneCmd: []string{"count"}, IsDirOnly: true}
	if r, ran := screenPrune(false)(target, false); !ran || r.Err != nil || starts() != 3 {
		t.Errorf("x: ran=%v, error %v, %d starts, want a third", ran, r.Err, starts())
	}
	if code, out := combinedOutput(t, func() int { return cmdDoctor([]string{"--fix", "--config", config}) }); code != 0 || starts() != 3 {
		t.Errorf("doctor --fix: exit %d, %d starts, want 0 and no other: %s", code, starts(), out)
	}
}

func TestACommandThatIsNotInstalledFails(t *testing.T) {
	f := newRunFixture(t)
	dir := filepath.Join(f.dir, "tidy")
	config := nativeConfig(t, f, "1B", "not-installed", dir)
	code, out := combinedOutput(t, func() int { return cmdRun([]string{"--config", config}) })
	if code != 1 || !strings.Contains(out, "[WARN] t0         exec: \"not-installed\": executable file not found") {
		t.Errorf("run: exit %d, want 1 and the failure: %s", code, out)
	}
	target := paths.Target{Name: "t0", Dir: dir, MaxBytes: 1, PruneCmd: []string{"not-installed"}, IsDirOnly: true}
	if r, ran := screenPrune(false)(target, false); !ran || r.Err == nil || !strings.Contains(r.Err.Error(), "executable file not found") {
		t.Errorf("x: ran=%v, error %v, want the failure", ran, r.Err)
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
		"native, missing and broken link": nativeConfig(t, f, "1B", "count", missing, dangling),
		"files, broken link":              files,
	} {
		for command, run := range map[string]func() int{
			"run":    func() int { return cmdRun([]string{"--config", config}) },
			"doctor": func() int { return cmdDoctor([]string{"--fix", "--config", config}) },
		} {
			if code, out := combinedOutput(t, run); code != 0 || strings.Contains(out, "t0") || strings.Contains(out, "t1") {
				t.Errorf("%s, %s: exit %d, want 0 and nothing about it: %s", name, command, code, out)
			}
		}
	}
	if n := starts(); n != 0 {
		t.Errorf("the command started %d times", n)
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
