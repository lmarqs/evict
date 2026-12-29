package main

import (
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alexrios/evict/paths"
)

func TestProtectedDirs(t *testing.T) {
	account, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	for home, want := range map[string][]string{
		"/elsewhere": {"/elsewhere", account.HomeDir},
		"":           {account.HomeDir},
	} {
		t.Setenv("HOME", home)
		got := protectedDirs()
		for _, dir := range want {
			if !slices.Contains(got, dir) {
				t.Errorf("HOME=%q: got %q, want it to hold %s", home, got, dir)
			}
		}
		if slices.Contains(got, "") {
			t.Errorf("HOME=%q: got an empty path in %q", home, got)
		}
	}
}

func TestRunCountsAllocatedDiskSpace(t *testing.T) {
	f := newRunFixture(t)
	dir := filepath.Join(f.dir, "holes")
	sparse := filepath.Join(dir, "sparse")
	writeFile(t, sparse, "", 0o644)
	if err := os.Truncate(sparse, 1<<20); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-10 * time.Hour)
	if err := os.Chtimes(sparse, old, old); err != nil {
		t.Fatal(err)
	}

	config := filepath.Join(f.dir, "holes.toml")
	target := "mode = \"replace\"\n[[target]]\nname = \"holes\"\npath = \"" + dir + "\"\nmax_size = \"512KiB\"\n"
	for _, tc := range []struct {
		size    string
		kept    bool
		indexed string
	}{
		{"size = \"allocated\"\n", true, ""}, // a run knows one size, and an entry needs both
		{"", false, dir + " exists=true bytes=0\n"},
	} {
		writeFile(t, config, tc.size+target, 0o644)
		if code, out := combinedOutput(t, func() int { return cmdRun([]string{"--config", config}) }); code != 0 {
			t.Errorf("%q: exit %d: %s", tc.size, code, out)
		}
		if _, err := os.Stat(sparse); (err == nil) != tc.kept {
			t.Errorf("%q: stat %v, want kept=%v", tc.size, err, tc.kept)
		}
		if got := indexed(t); got != tc.indexed {
			t.Errorf("%q: index %q, want %q", tc.size, got, tc.indexed)
		}
	}
}

func TestPruneOneRefusesHome(t *testing.T) {
	f := newRunFixture(t)
	kept := filepath.Join(f.dir, "home", "kept")
	writeFile(t, kept, "x", 0o644)
	r, ran := pruneOne(paths.Target{Name: "home", Dir: filepath.Join(f.dir, "home"), MaxBytes: 1}, false, false)
	if !ran || r.Err == nil || !strings.HasPrefix(r.Err.Error(), "refused: ") {
		t.Errorf("ran=%v, error %v, want a refusal", ran, r.Err)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Error(err)
	}
}

func TestPruneOneKeepsAWipingCacheUnderItsLimit(t *testing.T) {
	f := newRunFixture(t)
	target := paths.Target{
		Name: "mod-under", Dir: filepath.Join(f.dir, "mod-under"),
		PruneCmd: []string{"go", "clean", "-modcache"}, IsDirOnly: true, MaxBytes: 1 << 20,
	}
	if r, ran := pruneOne(target, false, false); ran {
		t.Errorf("under its limit: ran %+v, want nothing", r)
	}
	target.MaxBytes = 10
	if r, ran := pruneOne(target, false, false); !ran || r.Err != nil {
		t.Errorf("over its limit: ran=%v, error %v, want it to run", ran, r.Err)
	}
}

func TestPruneOneReportsWhatAFailedCommandPrinted(t *testing.T) {
	f := newRunFixture(t)
	writeFile(t, filepath.Join(f.dir, "bin", "locks"), "#!/bin/sh\necho locked >&2\nexit 3\n", 0o755)
	target := paths.Target{Name: "tidy", Dir: filepath.Join(f.dir, "tidy"), PruneCmd: []string{"locks"}, IsDirOnly: true}

	_, stdout, stderr := capture(t, func() int {
		r, ran := pruneOne(target, false, false)
		if !ran || r.Err == nil || r.Err.Error() != "locked" {
			t.Errorf("ran=%v, error %v, want locked", ran, r.Err)
		}
		return 0
	})
	if stdout != "" || stderr != "" {
		t.Errorf("printed %q and %q over the screen", stdout, stderr)
	}
}
