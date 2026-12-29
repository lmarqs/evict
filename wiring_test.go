package main

import (
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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

func TestPruneOneRefusesHome(t *testing.T) {
	f := newRunFixture(t)
	kept := filepath.Join(f.dir, "home", "kept")
	writeFile(t, kept, "x", 0o644)
	r, ran := pruneOne(paths.Target{Name: "home", Dir: filepath.Join(f.dir, "home"), MaxBytes: 1}, false)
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
	if r, ran := pruneOne(target, false); ran {
		t.Errorf("under its limit: ran %+v, want nothing", r)
	}
	target.MaxBytes = 10
	if r, ran := pruneOne(target, false); !ran || r.Err != nil {
		t.Errorf("over its limit: ran=%v, error %v, want it to run", ran, r.Err)
	}
}

func TestPruneOneReportsWhatAFailedCommandPrinted(t *testing.T) {
	f := newRunFixture(t)
	writeFile(t, filepath.Join(f.dir, "bin", "locks"), "#!/bin/sh\necho locked >&2\nexit 3\n", 0o755)
	target := paths.Target{Name: "tidy", Dir: filepath.Join(f.dir, "tidy"), PruneCmd: []string{"locks"}, IsDirOnly: true}

	_, stdout, stderr := capture(t, func() int {
		r, ran := pruneOne(target, false)
		if !ran || r.Err == nil || r.Err.Error() != "locked" {
			t.Errorf("ran=%v, error %v, want locked", ran, r.Err)
		}
		return 0
	})
	if stdout != "" || stderr != "" {
		t.Errorf("printed %q and %q over the screen", stdout, stderr)
	}
}
