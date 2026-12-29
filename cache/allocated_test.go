//go:build linux || darwin

package cache

import (
	"crypto/rand"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
	"time"
)

func writeSparseFile(t *testing.T, path string, size int64) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
}

func blocksOf(t *testing.T, paths ...string) int64 {
	t.Helper()
	var total int64
	for _, path := range paths {
		var st syscall.Stat_t
		if err := syscall.Stat(path, &st); err != nil {
			t.Fatal(err)
		}
		total += int64(st.Blocks) * 512
	}
	return total
}

type scanner = func(dir string) (ScanResult, error)

// allScanners returns every scanner that lists files, and every one that only adds up sizes.
func allScanners(t *testing.T) (full, totals map[string]scanner) {
	t.Helper()
	full = map[string]scanner{"Scan": Scan, "scanPortable": scanPortable}
	totals = map[string]scanner{"ScanTotals": ScanTotals, "scanTotalsPortable": scanTotalsPortable}
	backendFull, backendTotals := backendScanners(t)
	maps.Copy(full, backendFull)
	maps.Copy(totals, backendTotals)
	return full, totals
}

func TestScannersRecordWhichFileItIs(t *testing.T) {
	dir := realTempDir(t)
	alone, linked := filepath.Join(dir, "alone"), filepath.Join(dir, "sub", "linked")
	writeSizedFile(t, alone, 10, time.Now().Add(-time.Hour))
	writeSizedFile(t, linked, 20, time.Now().Add(-2*time.Hour))
	if err := os.Link(linked, filepath.Join(t.TempDir(), "outside")); err != nil {
		t.Fatal(err)
	}

	want := map[string]FileEntry{}
	for path, links := range map[string]uint64{alone: 1, linked: 2} {
		var st syscall.Stat_t
		if err := syscall.Lstat(path, &st); err != nil {
			t.Fatal(err)
		}
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		want[path] = FileEntry{
			Path: path, Size: info.Size(), LastAccess: info.ModTime(),
			ID: fileID{Dev: uint64(st.Dev), Ino: uint64(st.Ino)}, HasID: links > 1, Links: links,
		}
	}

	scanners, _ := allScanners(t)
	for name, scan := range scanners {
		res, err := scan(dir)
		if err != nil || len(res.Files) != len(want) || res.root != dir {
			t.Errorf("%s: %+v, %v, want %d files under %s", name, res, err, len(want), dir)
		}
		for _, f := range res.Files {
			f.Allocated = 0 // TestAllocatedMatchesStat covers it
			if w := want[f.Path]; !f.LastAccess.Equal(w.LastAccess) {
				t.Errorf("%s: %s was last used %s, want %s", name, f.Path, f.LastAccess, w.LastAccess)
			}
			f.LastAccess = want[f.Path].LastAccess
			if f != want[f.Path] {
				t.Errorf("%s: got %+v, want %+v", name, f, want[f.Path])
			}
		}
	}
}

func TestAllocatedMatchesStat(t *testing.T) {
	dir := t.TempDir()
	sparse, full := filepath.Join(dir, "sparse"), filepath.Join(dir, "full")
	writeSparseFile(t, sparse, 1<<20)
	data := make([]byte, 10000)
	_, _ = rand.Read(data) // a file system that compresses would drop zeros
	if err := os.WriteFile(full, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(full, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}

	scanners, totals := allScanners(t)
	maps.Copy(scanners, totals)
	// ZFS allocates some seconds after a write, so only a scan between two equal readings counts.
	for range 10 {
		before := blocksOf(t, sparse, full)
		results := map[string]ScanResult{}
		for name, scan := range scanners {
			res, err := scan(dir)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			results[name] = res
		}
		if blocksOf(t, sparse, full) != before {
			time.Sleep(time.Second)
			continue
		}
		for name, res := range results {
			if res.AllocatedBytes != before || res.TotalBytes != 1<<20+10000 {
				t.Errorf("%s: %d allocated of %d bytes, want %d of %d", name, res.AllocatedBytes, res.TotalBytes, before, 1<<20+10000)
			}
		}
		return
	}
	t.Fatal("the allocated size never settled")
}

func TestAllocatedView(t *testing.T) {
	apparent := func() ScanResult {
		return ScanResult{Dir: "/c", Exists: true, TotalBytes: 30, AllocatedBytes: 12, Files: []FileEntry{
			{Path: "/c/a", Size: 10, Allocated: 4}, {Path: "/c/b", Size: 20, Allocated: 8},
		}}
	}
	original := apparent()
	want := ScanResult{Dir: "/c", Exists: true, TotalBytes: 12, AllocatedBytes: 12, Files: []FileEntry{
		{Path: "/c/a", Size: 4, Allocated: 4}, {Path: "/c/b", Size: 8, Allocated: 8},
	}}
	if got := original.Allocated(); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if !reflect.DeepEqual(original, apparent()) {
		t.Errorf("the original changed to %+v", original)
	}
}

func TestPruneAllocated(t *testing.T) {
	dir := t.TempDir()
	sparse := filepath.Join(dir, "sparse")
	writeSparseFile(t, sparse, 1<<20)

	in := PruneInput{Dir: dir, MaxBytes: 512 << 10, Allocated: true}
	if out, err := Prune(in); err != nil || out.RemovedFiles != 0 {
		t.Errorf("allocated: %+v, %v, want the file kept", out, err)
	}
	in.Allocated = false
	if out, err := Prune(in); err != nil || out.RemovedFiles != 1 {
		t.Errorf("apparent: %+v, %v, want the file removed", out, err)
	}
	if _, err := os.Stat(sparse); !os.IsNotExist(err) {
		t.Errorf("stat: %v, want it gone", err)
	}
}

func TestScannersFollowALinkAtTheEnd(t *testing.T) {
	root := t.TempDir()
	writeSizedFile(t, filepath.Join(root, "real", "f"), 7, time.Now())
	link := filepath.Join(root, "link")
	if err := os.Symlink(filepath.Join(root, "real"), link); err != nil {
		t.Fatal(err)
	}
	full, totals := allScanners(t)
	maps.Copy(full, totals)
	for name, scan := range full {
		for _, dir := range []string{link, link + "/"} {
			if res, err := scan(dir); err != nil || res.TotalBytes != 7 {
				t.Errorf("%s of %s: %d bytes, %v, want 7", name, dir, res.TotalBytes, err)
			}
		}
	}
}

// The kernel resolves home/link/.. to the parent of the link's target, and filepath.Clean to home.
func TestDotDotAfterALink(t *testing.T) {
	root := t.TempDir()
	spelled, reached := filepath.Join(root, "home", "docs", "f"), filepath.Join(root, "elsewhere", "docs", "f")
	old := time.Now().Add(-10 * time.Hour)
	writeSizedFile(t, spelled, 100, old)
	writeSizedFile(t, reached, 7, old)
	if err := os.Mkdir(filepath.Join(root, "elsewhere", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "elsewhere", "sub"), filepath.Join(root, "home", "link")); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "home", "link") + "/../docs"

	full, totals := allScanners(t)
	maps.Copy(full, totals)
	for name, scan := range full {
		if res, err := scan(dir); err != nil || res.TotalBytes != 7 {
			t.Errorf("%s: %d bytes, %v, want the 7 of %s", name, res.TotalBytes, err, reached)
		}
	}
	if out, err := Prune(PruneInput{Dir: dir, MaxAge: time.Hour}); err != nil || out.RemovedFiles != 1 {
		t.Errorf("got %+v, %v, want one file removed", out, err)
	}
	if _, err := os.Stat(reached); !os.IsNotExist(err) {
		t.Errorf("stat %v, want the file below the path gone", err)
	}
	if _, err := os.Stat(spelled); err != nil {
		t.Errorf("a file outside the path: %v", err)
	}
}
