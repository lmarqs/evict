package cache

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/alexrios/evict/internal/eviction"
)

func writeSizedFile(t *testing.T, path string, size int, modTime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatal(err)
	}
}

// realTempDir is t.TempDir as a scan names it: on macOS, that lies behind a link.
func realTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestPruneByAgeAndSizeLRU(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	oldFile := filepath.Join(dir, "old.bin")
	midFile := filepath.Join(dir, "mid.bin")
	newFile := filepath.Join(dir, "new.bin")

	writeSizedFile(t, oldFile, 100, now.Add(-40*24*time.Hour))
	writeSizedFile(t, midFile, 100, now.Add(-5*24*time.Hour))
	writeSizedFile(t, newFile, 100, now.Add(-1*24*time.Hour))

	// Dry run should not delete anything.
	dryOut, err := Prune(PruneInput{
		Dir:      dir,
		MaxAge:   30 * 24 * time.Hour,
		MaxBytes: 150,
		DryRun:   true,
		Now:      now,
	})
	if err != nil {
		t.Fatalf("dry-run failed: %v", err)
	}
	if dryOut.RemovedFiles != 2 || dryOut.ReclaimedBytes != 200 || dryOut.AfterBytes != 100 {
		t.Fatalf("unexpected dry-run output: %+v", dryOut)
	}
	if _, err := os.Stat(oldFile); err != nil {
		t.Fatalf("dry-run deleted old file: %v", err)
	}

	// Real run evicts oldFile (age) and midFile (LRU size cap), keeping newFile.
	out, err := Prune(PruneInput{
		Dir:      dir,
		MaxAge:   30 * 24 * time.Hour,
		MaxBytes: 150,
		DryRun:   false,
		Now:      now,
	})
	if err != nil {
		t.Fatalf("prune failed: %v", err)
	}
	if out.RemovedFiles != 2 || out.ReclaimedBytes != 200 || out.AfterBytes != 100 {
		t.Fatalf("unexpected prune output: %+v", out)
	}
	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Fatalf("expected oldFile removed, got err=%v", err)
	}
	if _, err := os.Stat(midFile); !os.IsNotExist(err) {
		t.Fatalf("expected midFile removed, got err=%v", err)
	}
	if _, err := os.Stat(newFile); err != nil {
		t.Fatalf("expected newFile kept, got err=%v", err)
	}
}

func TestRemoveFile(t *testing.T) {
	old := time.Now().Add(-10 * time.Hour)
	for name, tc := range map[string]struct {
		change func(t *testing.T, path string)
		err    error
		gone   bool
	}{
		"unchanged": {
			change: func(*testing.T, string) {},
			gone:   true,
		},
		"written since the scan": {
			change: func(t *testing.T, path string) {
				if err := os.Chtimes(path, old, time.Now()); err != nil {
					t.Fatal(err)
				}
			},
			err: eviction.ErrInUse,
		},
		"replaced by a newer file": {
			change: func(t *testing.T, path string) {
				newer := filepath.Join(t.TempDir(), "newer")
				writeSizedFile(t, newer, 100, time.Now())
				if err := os.Rename(newer, path); err != nil {
					t.Fatal(err)
				}
			},
			err: eviction.ErrInUse,
		},
		"replaced by a symbolic link": {
			change: func(t *testing.T, path string) {
				target := filepath.Join(filepath.Dir(path), "target")
				if err := os.Rename(path, target); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if _, err := os.Stat(target); err != nil {
						t.Errorf("the link's target: %v", err)
					}
				})
			},
			err: eviction.ErrInUse,
		},
		"replaced by another file with the same times": {
			change: func(t *testing.T, path string) {
				other := filepath.Join(t.TempDir(), "other")
				writeSizedFile(t, other, 100, old)
				if err := os.Rename(other, path); err != nil {
					t.Fatal(err)
				}
			},
			err: eviction.ErrInUse,
		},
		"its directory moved out and replaced by a link": {
			change: func(t *testing.T, path string) {
				dir, outside := filepath.Dir(path), filepath.Join(t.TempDir(), "outside")
				if err := os.Rename(dir, outside); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, dir); err != nil {
					t.Fatal(err)
				}
			},
			err: eviction.ErrInUse,
		},
		"already gone": {
			change: func(t *testing.T, path string) {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			},
			gone: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeSizedFile(t, filepath.Join(dir, "sub", "f"), 100, old)
			scan, err := Scan(dir)
			if err != nil || len(scan.Files) != 1 {
				t.Fatalf("scan: %+v, %v", scan, err)
			}
			f := scan.Files[0]
			d, err := openDeleter(scan.root)
			if err != nil {
				t.Fatal(err)
			}
			defer d.close()
			tc.change(t, f.Path)

			if err := d.remove(f); !errors.Is(err, tc.err) {
				t.Errorf("error %v, want %v", err, tc.err)
			}
			if _, err := os.Lstat(f.Path); os.IsNotExist(err) != tc.gone {
				t.Errorf("lstat afterwards: %v, want gone=%v", err, tc.gone)
			}
		})
	}
}

// A link that got the times and the inode number of the deleted file differs from it only in its type.
func TestRemoveFileKeepsALinkThatLooksLikeTheFile(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "f")
	if err := os.Symlink("target", link); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	id, _, _ := getHardlinkID(info)
	d, err := openDeleter(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()

	if err := d.remove(FileEntry{Path: link, LastAccess: lastAccessTime(info), ID: id}); !errors.Is(err, eviction.ErrInUse) {
		t.Errorf("error %v, want %v", err, eviction.ErrInUse)
	}
	if _, err := os.Lstat(link); err != nil {
		t.Error(err)
	}
}

func TestRemoveFileWithoutAKnownInode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f")
	writeSizedFile(t, path, 100, time.Now().Add(-10*time.Hour))
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	d, err := openDeleter(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()

	if err := d.remove(FileEntry{Path: path, LastAccess: lastAccessTime(info)}); err != nil {
		t.Error(err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("lstat afterwards: %v, want it gone", err)
	}
}

func TestPruneNamesTheWholePathInAnError(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root deletes in a read-only directory")
	}
	dir := realTempDir(t)
	sub := filepath.Join(dir, "sub")
	writeSizedFile(t, filepath.Join(sub, "f"), 100, time.Now().Add(-10*time.Hour))
	if err := os.Chmod(sub, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sub, 0o755) })

	_, err := Prune(PruneInput{Dir: dir, MaxAge: time.Hour})
	if want := "remove " + filepath.Join(sub, "f") + ": permission denied"; err == nil || err.Error() != want {
		t.Errorf("error %v, want %s", err, want)
	}
}

func TestPruneThroughALinkAtTheTop(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "real", "sub", "f")
	writeSizedFile(t, file, 100, time.Now().Add(-10*time.Hour))
	link := filepath.Join(root, "link")
	if err := os.Symlink(filepath.Join(root, "real"), link); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{link, link + "/"} {
		writeSizedFile(t, file, 100, time.Now().Add(-10*time.Hour))
		if out, err := Prune(PruneInput{Dir: dir, MaxAge: time.Hour}); err != nil || out.RemovedFiles != 1 {
			t.Errorf("%s: %+v, %v, want one file removed", dir, out, err)
		}
		if _, err := os.Lstat(file); !os.IsNotExist(err) {
			t.Errorf("%s: lstat afterwards: %v, want it gone", dir, err)
		}
	}
}

func TestALinkThatChangesAfterTheScan(t *testing.T) {
	for name, scan := range map[string]func(string) (ScanResult, error){"Scan": Scan, "scanPortable": scanPortable} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			scanned, other := filepath.Join(root, "a", "cache", "f"), filepath.Join(root, "b", "cache", "f")
			writeSizedFile(t, scanned, 100, time.Now().Add(-10*time.Hour))
			if err := os.MkdirAll(filepath.Dir(other), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(scanned, other); err != nil { // the same file, so only its directory tells them apart
				t.Fatal(err)
			}
			link := filepath.Join(root, "link")
			if err := os.Symlink("a", link); err != nil {
				t.Fatal(err)
			}

			res, err := scan(filepath.Join(link, "cache"))
			if err != nil || len(res.Files) != 1 {
				t.Fatalf("scan: %+v, %v", res, err)
			}
			if err := os.Remove(link); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("b", link); err != nil {
				t.Fatal(err)
			}
			d, err := openDeleter(res.root)
			if err != nil {
				t.Fatal(err)
			}
			defer d.close()

			if err := d.remove(res.Files[0]); err != nil {
				t.Error(err)
			}
			if _, err := os.Lstat(scanned); !os.IsNotExist(err) {
				t.Errorf("the scanned file: %v, want it gone", err)
			}
			if _, err := os.Lstat(other); err != nil {
				t.Errorf("the file in the other directory: %v", err)
			}
		})
	}
}

func TestPruneMissingDir(t *testing.T) {
	out, err := Prune(PruneInput{Dir: filepath.Join(t.TempDir(), "does-not-exist")})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Exists {
		t.Fatalf("expected Exists=false, got %+v", out)
	}
}

func TestPruneWithALinkOutside(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "cache")
	inside, outside := filepath.Join(dir, "f"), filepath.Join(root, "outside")
	writeSizedFile(t, inside, 5000, time.Now().Add(-10*time.Hour))
	if err := os.Link(inside, outside); err != nil {
		t.Fatal(err)
	}

	out, err := Prune(PruneInput{Dir: dir, MaxAge: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if out.RemovedFiles != 1 || out.ReclaimedBytes != 0 || out.AfterBytes != 0 {
		t.Errorf("got %+v, want one file removed, 0 bytes reclaimed and 0 left", out)
	}
	if data, err := os.ReadFile(outside); err != nil || len(data) != 5000 {
		t.Errorf("the outside link reads %d bytes, %v", len(data), err)
	}
}

func TestScanCountsLinks(t *testing.T) {
	dir := t.TempDir()
	writeSizedFile(t, filepath.Join(dir, "alone"), 10, time.Now())
	writeSizedFile(t, filepath.Join(dir, "linked"), 10, time.Now())
	if err := os.Link(filepath.Join(dir, "linked"), filepath.Join(t.TempDir(), "outside")); err != nil {
		t.Fatal(err)
	}
	scan, err := Scan(dir)
	if err != nil || len(scan.Files) != 2 {
		t.Fatalf("scan: %+v, %v", scan, err)
	}
	for _, f := range scan.Files {
		if want := map[string]uint64{"alone": 1, "linked": 2}[filepath.Base(f.Path)]; f.Links != want {
			t.Errorf("%s: %d links, want %d", f.Path, f.Links, want)
		}
	}
}
