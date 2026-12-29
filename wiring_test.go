package main

import (
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alexrios/evict/cache"
	"github.com/alexrios/evict/index"
	"github.com/alexrios/evict/internal/eviction"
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
		"relative":   {"relative", account.HomeDir}, // for the runner to refuse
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

func TestSame(t *testing.T) {
	dir := t.TempDir()
	real, link, file := filepath.Join(dir, "real"), filepath.Join(dir, "link"), filepath.Join(dir, "file")
	locked := filepath.Join(dir, "locked")
	for _, path := range []string{real, filepath.Join(locked, "inside")} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	writeFile(t, file, "x", 0o644)

	missing := filepath.Join(dir, "missing")
	for _, tc := range []struct {
		a, b string
		same bool
	}{{link, real, true}, {real, dir, false}, {missing, real, false}, {real, missing, false}} {
		if same, err := (diskCaches{}).Same(tc.a, tc.b); err != nil || same != tc.same {
			t.Errorf("%s and %s: %v, %v, want %v", tc.a, tc.b, same, err, tc.same)
		}
	}

	unknown := []string{filepath.Join(file, "below-a-file")}
	if os.Getuid() != 0 { // root reads everything
		if err := os.Chmod(locked, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
		unknown = append(unknown, filepath.Join(locked, "inside"))
	}
	for _, path := range unknown {
		for _, pair := range [][2]string{{path, real}, {real, path}} {
			if same, err := (diskCaches{}).Same(pair[0], pair[1]); err == nil {
				t.Errorf("%q: got %v without an error", pair, same)
			}
		}
	}
}

func TestResolve(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir()) // on macOS it lies behind a link
	if err != nil {
		t.Fatal(err)
	}
	real, file := filepath.Join(dir, "real"), filepath.Join(dir, "file")
	if err := os.MkdirAll(filepath.Join(real, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, file, "x", 0o644)
	for name, to := range map[string]string{"link": "real", "second": "link", "dangling": "missing", "loop": "loop"} {
		if err := os.Symlink(to, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}

	for name, want := range map[string]string{
		"real": real, "link": real, "link/": real, "second/./sub/": filepath.Join(real, "sub"),
		"missing": "", "dangling": "", "missing/below": "",
	} {
		got, exists, err := diskCaches{}.Resolve(dir + "/" + name)
		if got != want || exists != (want != "") || err != nil {
			t.Errorf("%s: got %q, %v, %v, want %q", name, got, exists, err, want)
		}
	}
	for _, name := range []string{"loop", "file/below"} {
		if got, exists, err := (diskCaches{}).Resolve(dir + "/" + name); err == nil || exists {
			t.Errorf("%s: got %q, %v, %v, want an error", name, got, exists, err)
		}
	}
}

// switchedCaches points a link elsewhere after the check, right before the walk.
type switchedCaches struct {
	diskCaches
	link, to string
}

func (c switchedCaches) Evict(dir string, limits eviction.Limits, dryRun bool) (eviction.Outcome, error) {
	if err := os.Remove(c.link); err != nil {
		return eviction.Outcome{}, err
	}
	if err := os.Symlink(c.to, c.link); err != nil {
		return eviction.Outcome{}, err
	}
	return c.diskCaches.Evict(dir, limits, dryRun)
}

func TestRunStaysInTheDirectoryItChecked(t *testing.T) {
	f := newRunFixture(t)
	home, real, link := filepath.Join(f.dir, "home"), filepath.Join(f.dir, "real"), filepath.Join(f.dir, "link")
	notes, cached := filepath.Join(home, "notes"), filepath.Join(real, "cached")
	writeFile(t, notes, "0123456789", 0o644)
	writeFile(t, cached, "0123456789", 0o644)
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}

	ignore := func(eviction.Result) {}
	results := eviction.Runner{
		Caches: switchedCaches{link: link, to: home}, Commands: processes{}, Index: sizeIndex{},
		Protected: protectedDirs(), Started: ignore, Finished: ignore,
	}.Run([]paths.Target{{Name: "x", Dir: link, MaxBytes: 1}}, eviction.Options{})

	if len(results) != 1 || results[0].Err != nil || results[0].Target.Dir != link || results[0].Outcome.RemovedFiles != 1 {
		t.Errorf("got %+v, want one file removed for %s", results, link)
	}
	if _, err := os.Stat(notes); err != nil {
		t.Errorf("the home directory lost a file: %v", err)
	}
	if _, err := os.Stat(cached); !os.IsNotExist(err) {
		t.Errorf("stat %v, want the cached file gone", err)
	}
	if got := indexed(t); !strings.HasPrefix(got, link+" ") {
		t.Errorf("index %q, want an entry for %s", got, link)
	}
}

func TestPruneOneNamesTheConfiguredPath(t *testing.T) {
	f := newRunFixture(t)
	link := filepath.Join(f.dir, "link")
	if err := os.Symlink(filepath.Join(f.dir, "not-a-dir"), link); err != nil {
		t.Fatal(err)
	}
	files := paths.Target{Name: "files", Dir: link, MaxBytes: 1}
	wiping := paths.Target{Name: "wiping", Dir: link, MaxBytes: 1, PruneCmd: []string{"go", "clean", "-modcache"}, IsDirOnly: true}
	for _, target := range []paths.Target{files, wiping} {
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
