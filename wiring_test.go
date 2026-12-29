package main

import (
	"path/filepath"
	"testing"

	"github.com/alexrios/evict/paths"
)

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
