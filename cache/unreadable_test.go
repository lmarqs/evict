//go:build linux || darwin

package cache

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/alexrios/evict/internal/eviction"
)

// lock takes permissions away from dir until the end of the test.
func lock(t *testing.T, dir string, mode os.FileMode) {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
}

func TestScannersReportAnUnreadableCache(t *testing.T) {
	scanners, totals := allScanners(t)
	maps.Copy(scanners, totals)
	for name, mode := range map[string]os.FileMode{"no access": 0, "names only": 0o400, "no names": 0o100} {
		t.Run(name, func(t *testing.T) {
			parent := realTempDir(t)
			dir, link := filepath.Join(parent, "cache"), filepath.Join(parent, "link")
			writeSizedFile(t, filepath.Join(dir, "a"), 10, time.Now())
			writeSizedFile(t, filepath.Join(dir, "b"), 10, time.Now())
			if err := os.Symlink(dir, link); err != nil {
				t.Fatal(err)
			}
			lock(t, dir, mode)
			for scanner, scan := range scanners {
				for _, path := range []string{dir, link} {
					res, err := scan(path)
					if want := (eviction.UnreadableError{Dir: path, Whole: true, Err: syscall.EACCES}); err != want {
						t.Errorf("%s: error %#v, want %#v", scanner, err, want)
					}
					if res.Exists || res.TotalBytes != 0 || res.AllocatedBytes != 0 || len(res.Files) != 0 {
						t.Errorf("%s: got %+v, want nothing measured", scanner, res)
					}
				}
			}
		})
	}
}

func TestScannersReportACacheBelowAnUnreadableDirectory(t *testing.T) {
	parent := filepath.Join(realTempDir(t), "parent")
	dir := filepath.Join(parent, "cache")
	writeSizedFile(t, filepath.Join(dir, "file"), 10, time.Now())
	lock(t, parent, 0)
	scanners, totals := allScanners(t)
	maps.Copy(scanners, totals)
	for scanner, scan := range scanners {
		res, err := scan(dir)
		if want := (eviction.UnreadableError{Dir: dir, Whole: true, Err: syscall.EACCES}); err != want || res.Exists {
			t.Errorf("%s: got %+v, %#v, want %#v", scanner, res, err, want)
		}
	}
}

func TestScannersMeasureWhatTheyCanRead(t *testing.T) {
	full, totals := allScanners(t)
	for name, tc := range map[string]struct {
		locked []string
		mode   os.FileMode
		more   int
	}{
		"one":              {[]string{"b"}, 0, 0},
		"one, names only":  {[]string{"b"}, 0o400, 0},
		"one, no names":    {[]string{"b"}, 0o100, 0},
		"several":          {[]string{"d", "b", "c/deep"}, 0, 2},
		"several, by name": {[]string{"d", "b", "c/deep"}, 0o400, 2},
	} {
		t.Run(name, func(t *testing.T) {
			dir := realTempDir(t)
			readable := filepath.Join(dir, "a", "file")
			writeSizedFile(t, readable, 10, time.Now())
			for _, sub := range tc.locked {
				for _, file := range []string{"x", "y", "z"} {
					writeSizedFile(t, filepath.Join(dir, sub, file), 100, time.Now())
				}
				lock(t, filepath.Join(dir, sub), tc.mode)
			}
			want := eviction.UnreadableError{Dir: filepath.Join(dir, "b"), More: tc.more, Err: syscall.EACCES}
			check := func(scanner string, res ScanResult, err error) {
				t.Helper()
				if err != want {
					t.Errorf("%s: error %#v, want %#v", scanner, err, want)
				}
				if !res.Exists || res.Dir != dir || res.TotalBytes != 10 {
					t.Errorf("%s: got %+v, want the 10 bytes of %s", scanner, res, dir)
				}
			}
			for scanner, scan := range full {
				res, err := scan(dir)
				check(scanner, res, err)
				if len(res.Files) != 1 || res.Files[0].Path != readable {
					t.Errorf("%s: files %+v, want %s", scanner, res.Files, readable)
				}
			}
			for scanner, scan := range totals {
				res, err := scan(dir)
				check(scanner, res, err)
			}

			healthy := filepath.Join(dir, "a")
			for scanner, scan := range map[string]func([]string) ([]ScanResult, []error){
				"ScanTotalsMany": ScanTotalsMany, "scanTotalsManyPortable": scanTotalsManyPortable,
			} {
				res, errs := scan([]string{healthy, dir})
				check(scanner, res[1], errs[1])
				if errs[0] != nil || res[0].TotalBytes != 10 {
					t.Errorf("%s: got %+v, %v for the healthy cache, want 10 bytes", scanner, res[0], errs[0])
				}
			}
		})
	}
}

func TestAnotherErrorWinsOverAnUnreadableDirectory(t *testing.T) {
	dir := realTempDir(t)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	// Deeper than the longest path that the system opens.
	if err := root.MkdirAll(strings.Repeat(strings.Repeat("d", 200)+"/", 25), 0o755); err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(dir, "a")
	if err := os.Mkdir(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	lock(t, locked, 0)
	scanners, totals := allScanners(t)
	maps.Copy(scanners, totals)
	for scanner, scan := range scanners {
		res, err := scan(dir)
		if !errors.Is(err, syscall.ENAMETOOLONG) || errors.Is(err, os.ErrPermission) || res.Exists {
			t.Errorf("%s: got %+v, %v, want only that the path is too long", scanner, res, err)
		}
	}
}

func TestPruneEvictsWhatItCanSee(t *testing.T) {
	for _, dryRun := range []bool{true, false} {
		dir := realTempDir(t)
		old, recent, locked := filepath.Join(dir, "old"), filepath.Join(dir, "recent"), filepath.Join(dir, "locked")
		writeSizedFile(t, old, 10, time.Now().Add(-10*time.Hour))
		writeSizedFile(t, recent, 20, time.Now())
		writeSizedFile(t, filepath.Join(locked, "old"), 100, time.Now().Add(-10*time.Hour))
		lock(t, locked, 0)

		out, err := Prune(PruneInput{Dir: dir, MaxAge: time.Hour, DryRun: dryRun})
		want := eviction.UnreadableError{Dir: locked, Err: syscall.EACCES}
		if got, _ := errors.AsType[eviction.UnreadableError](err); got != want || err.Error() != want.Error() {
			t.Errorf("dry run %v: error %v, want %v", dryRun, err, want)
		}
		if want := (PruneOutput{Exists: true, BeforeBytes: 30, AfterBytes: 20, ReclaimedBytes: 10, RemovedFiles: 1, DryRun: dryRun}); out != want {
			t.Errorf("got %+v, want %+v", out, want)
		}
		if _, err := os.Stat(old); os.IsNotExist(err) == dryRun {
			t.Errorf("dry run %v: stat of the old file: %v", dryRun, err)
		}
		if _, err := os.Stat(recent); err != nil {
			t.Error(err)
		}
	}
}

func TestPruneJoinsAFailedDeletion(t *testing.T) {
	dir := realTempDir(t)
	fixed, locked := filepath.Join(dir, "fixed"), filepath.Join(dir, "locked")
	writeSizedFile(t, filepath.Join(fixed, "old"), 10, time.Now().Add(-10*time.Hour))
	writeSizedFile(t, filepath.Join(locked, "old"), 100, time.Now())
	lock(t, fixed, 0o555)
	lock(t, locked, 0)
	out, err := Prune(PruneInput{Dir: dir, MaxAge: time.Hour})
	if _, ok := errors.AsType[eviction.UnreadableError](err); !ok || !strings.Contains(err.Error(), "remove "+filepath.Join(fixed, "old")) {
		t.Errorf("error %v, want the unreadable directory and the failed deletion", err)
	}
	if !out.Exists || out.RemovedFiles != 0 || out.AfterBytes != 10 {
		t.Errorf("got %+v, want 10 bytes left", out)
	}
}
