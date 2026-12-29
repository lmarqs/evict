package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alexrios/evict/paths"
)

// The real go wipes the GOMODCACHE of its environment, which may have changed since evict init.
func TestInitWritesAGoCommandForTheListedCache(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	run := func() int { return cmdRun(nil) }
	fix := func() int { return cmdDoctor([]string{"--fix"}) }
	const limit = 10 << 30 // what init writes
	for name, tc := range map[string]struct {
		command func() int
		size    int64
	}{
		"run, over":           {run, limit + 1},
		"run, under":          {run, limit},
		"doctor --fix, over":  {fix, limit + 1},
		"doctor --fix, under": {fix, limit},
	} {
		t.Run(name, func(t *testing.T) {
			home := newHome(t)
			listed, other := filepath.Join(home, "listed cache", "module"), filepath.Join(home, "other", "module")
			// A go that starts telemetry in the background would still write there while the test cleans up.
			writeFile(t, filepath.Join(home, ".config", "go", "telemetry", "mode"), "off", 0o644)
			for _, file := range []string{listed, other} {
				writeFile(t, file, "", 0o644)
				if err := os.Truncate(file, tc.size); err != nil { // a hole
					t.Fatal(err)
				}
			}

			t.Setenv("GOMODCACHE", filepath.Dir(listed))
			if code := cmdInit(nil); code != 0 {
				t.Fatalf("init: exit %d", code)
			}
			t.Setenv("GOMODCACHE", filepath.Dir(other))
			starts := tc.size > limit
			if code, out := combinedOutput(t, tc.command); code != 0 || strings.Contains(out, "-modcache") != starts {
				t.Errorf("exit %d, want 0 and a command only over the limit: %s", code, out)
			}
			if _, err := os.Stat(other); err != nil {
				t.Errorf("the cache that is not listed: %v", err)
			}
			if _, err := os.Stat(listed); os.IsNotExist(err) != starts {
				t.Errorf("the listed cache: stat %v, want it gone only over the limit", err)
			}
		})
	}
}

// The stand-ins record what they are told; the real tools take the same arguments.
func TestInitWritesUvAndPnpmCommandsForTheListedCache(t *testing.T) {
	f := newRunFixture(t)
	home := newHome(t)
	record := filepath.Join(f.dir, "record")
	for _, tool := range []string{"uv", "pnpm"} {
		writeFile(t, filepath.Join(f.dir, "bin", tool), "#!/bin/sh\necho \""+tool+" $*\" >> "+record+"\n", 0o755)
	}
	uv := filepath.Join(home, "uv")
	t.Setenv("UV_CACHE_DIR", uv)
	pnpm := pnpmStore(t)
	for _, dir := range []string{uv, pnpm} {
		writeFile(t, filepath.Join(dir, "x"), "", 0o644)
		if err := os.Truncate(filepath.Join(dir, "x"), 11<<30); err != nil { // a hole, over the limits that init writes
			t.Fatal(err)
		}
	}
	if code := cmdInit(nil); code != 0 {
		t.Fatalf("init: exit %d", code)
	}
	t.Setenv("UV_CACHE_DIR", filepath.Join(home, "other"))
	if code, out := combinedOutput(t, func() int { return cmdRun(nil) }); code != 0 {
		t.Errorf("exit %d, want 0: %s", code, out)
	}
	want := "uv cache prune --cache-dir " + uv + "\npnpm store prune --store-dir " + pnpm + "\n"
	if got := readFile(t, record); got != want {
		t.Errorf("ran %q, want %q", got, want)
	}
}

func pnpmStore(t *testing.T) string {
	t.Helper()
	for _, target := range paths.DefaultTargets() {
		if target.Name == "pnpm" {
			return target.Dir
		}
	}
	t.Fatal("no pnpm target")
	return ""
}
