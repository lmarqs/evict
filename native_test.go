package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// badDirs returns directories that no native command may start for, by what is wrong with them. Each holds more than
// the 1 byte that nativeConfig allows, where it can hold anything.
func badDirs(t *testing.T, f runFixture) map[string]string {
	t.Helper()
	t.Chdir(f.dir)
	home := filepath.Join(f.dir, "home")
	writeFile(t, filepath.Join(home, "notes"), "0123456789", 0o644)
	loop := filepath.Join(f.dir, "loop")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	dirs := map[string]string{
		"home":          home,
		"parent":        f.dir,
		"relative":      "tidy",
		"dot-dot":       f.dir + "/fail/../tidy",
		"file":          filepath.Join(f.dir, "not-a-dir"),
		"loop":          loop,
		"below-a-file":  filepath.Join(f.dir, "not-a-dir", "x"),
		"relative-file": "not-a-dir",
	}
	if os.Getuid() != 0 { // root reads everything
		locked := filepath.Join(f.dir, "locked")
		writeFile(t, filepath.Join(locked, "x"), "0123456789", 0o644)
		if err := os.Chmod(locked, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
		dirs["unreadable"] = locked
	}
	return dirs
}

// nativeConfig writes a configuration with one target per directory, each over its limit, that runs command.
func nativeConfig(t *testing.T, f runFixture, command string, dirs ...string) string {
	t.Helper()
	var config strings.Builder
	config.WriteString("mode = \"replace\"\n")
	for i, dir := range dirs {
		fmt.Fprintf(&config, "[[target]]\nname = \"t%d\"\npath = %q\nmax_size = \"1B\"\nprune_cmd = [%q]\n", i, dir, command)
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
	log := filepath.Join(f.dir, "home", "starts")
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
			config := nativeConfig(t, f, command, dir)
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
		config := nativeConfig(t, f, "count", dir)
		code, out := combinedOutput(t, func() int { return cmdDoctor([]string{"--fix", "--config", config}) })
		if code != 1 || !strings.Contains(out, "[FAIL] cache:t0") || !strings.Contains(out, "1 of 1 fix(es) failed.") {
			t.Errorf("%s: exit %d, want 1 and one failure: %s", name, code, out)
		}
		code, stdout, stderr := capture(t, func() int { return cmdDoctor([]string{"--fix", "--json", "--config", config}) })
		if code != 1 || !strings.Contains(stdout, `"ok":false,"error":"`) || !strings.Contains(stdout, `"failed":1,"executed":0`) {
			t.Errorf("%s: exit %d, want 1 and one failure in the JSON: %s%s", name, code, stdout, stderr)
		}
	}
	if n := starts(); n != 0 {
		t.Errorf("the command started %d times", n)
	}
}

func TestDoctorFixGoesOnAfterABadDirectory(t *testing.T) {
	f := newRunFixture(t)
	starts := countStarts(t, f)
	good := filepath.Join(f.dir, "tidy")
	for _, dirs := range [][]string{{f.dir, good}, {good, f.dir}} {
		before := starts()
		config := nativeConfig(t, f, "count", dirs...)
		code, out := combinedOutput(t, func() int { return cmdDoctor([]string{"--fix", "--config", config}) })
		if code != 1 || !strings.Contains(out, "refused: ") || !strings.Contains(out, "1 of 2 fix(es) failed.") {
			t.Errorf("%q: exit %d, want 1 and one refusal: %s", dirs, code, out)
		}
		if n := starts() - before; n != 1 {
			t.Errorf("%q: the command started %d times, want once for %s", dirs, n, good)
		}
	}
}
