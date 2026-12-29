//go:build linux || darwin

package cache

import (
	"crypto/rand"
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

	scanners := map[string]func(string) (ScanResult, error){
		"Scan": Scan, "ScanTotals": ScanTotals, "scanTotalsPortable": scanTotalsPortable,
	}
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
