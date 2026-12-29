package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/alexrios/evict/cache"
	"github.com/alexrios/evict/index"
	"github.com/alexrios/evict/internal/eviction"
	"github.com/alexrios/evict/paths"
)

func TestPruneOneNamesTheConfiguredPath(t *testing.T) {
	f := newRunFixture(t)
	link := filepath.Join(f.dir, "link")
	if err := os.Symlink(filepath.Join(f.dir, "not-a-dir"), link); err != nil {
		t.Fatal(err)
	}
	files := paths.Target{Name: "files", Dir: link, MaxBytes: 1}
	native := paths.Target{Name: "native", Dir: link, MaxBytes: 1, PruneCmd: []string{"tidy"}, IsDirOnly: true}
	for _, target := range []paths.Target{files, native} {
		r, ran := pruneOne(target, false, false)
		if want := "not a directory: " + link; !ran || r.Err == nil || r.Err.Error() != want {
			t.Errorf("%s: ran=%v, error %v, want %s", target.Name, ran, r.Err, want)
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
	target := "[[target]]\nname = \"holes\"\npath = \"" + dir + "\"\nmax_size = \"512KiB\"\n"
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

func TestScreenPruneDeletesNothingInADryRun(t *testing.T) {
	f := newRunFixture(t)
	target := paths.Target{Name: "aged", Dir: filepath.Join(f.dir, "aged"), MaxAge: 24 * time.Hour}
	old := filepath.Join(target.Dir, "old")
	for _, dryRun := range []bool{true, false} {
		r, ran := screenPrune(false)(target, dryRun)
		if !ran || r.Err != nil || r.Outcome.RemovedFiles != 1 || r.Outcome.DryRun != dryRun {
			t.Errorf("dry=%v: ran=%v, %+v, want one file", dryRun, ran, r)
		}
		if _, err := os.Stat(old); (err == nil) != dryRun {
			t.Errorf("dry=%v: stat %v", dryRun, err)
		}
	}
}

func TestDiskCachesKeepAYoungFile(t *testing.T) {
	f := newRunFixture(t)
	dir := filepath.Join(f.dir, "under") // one file, an hour old
	for minAge, removed := range map[time.Duration]int{2 * time.Hour: 0, 0: 1} {
		out, err := diskCaches{}.Evict(dir, eviction.Limits{MinAge: minAge, MaxBytes: 1}, true)
		if err != nil || out.RemovedFiles != removed {
			t.Errorf("minimum age %s: %+v, %v, want %d files removed", minAge, out, err, removed)
		}
	}
}

func TestSizeIndexForgetsAnEntryItCannotKeepWhole(t *testing.T) {
	newRunFixture(t)
	for allocated, want := range map[bool]string{true: "", false: "/c exists=true bytes=5\n"} {
		if err := index.UpdateTarget(index.DefaultIndexPath(), "/c", cache.ScanResult{Exists: true, TotalBytes: 9, AllocatedBytes: 9}, time.Now()); err != nil {
			t.Fatal(err)
		}
		sizeIndex{allocated: allocated}.Record("/c", 5)
		if got := indexed(t); got != want {
			t.Errorf("allocated=%v: index %q, want %q", allocated, got, want)
		}
	}
}

func TestPruneOneStartsACommandOnlyOverTheLimit(t *testing.T) {
	f := newRunFixture(t)
	target := paths.Target{
		Name: "tidy", Dir: filepath.Join(f.dir, "tidy"),
		PruneCmd: []string{"tidy"}, IsDirOnly: true, MaxBytes: 1 << 20,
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
	target := paths.Target{Name: "tidy", Dir: filepath.Join(f.dir, "tidy"), MaxBytes: 1, PruneCmd: []string{"locks"}, IsDirOnly: true}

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
