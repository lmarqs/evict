package cache

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestScannersReportAnUnreadableRoot(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	scanners, totals := allScanners(t)
	maps.Copy(scanners, totals)
	for name, mode := range map[string]os.FileMode{"no access": 0, "names only": 0o400, "no names": 0o100} {
		dir := filepath.Join(t.TempDir(), "cache")
		writeSizedFile(t, filepath.Join(dir, "file"), 10, time.Now())
		if err := os.Chmod(dir, mode); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
		for scannerName, scan := range scanners {
			if res, err := scan(dir); !errors.Is(err, os.ErrPermission) {
				t.Errorf("%s, %s: got %+v, %v, want a permission error", name, scannerName, res, err)
			}
		}
	}
}

func TestScannersSkipAnUnreadableSubdirectory(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	dir := t.TempDir()
	locked := filepath.Join(dir, "locked")
	writeSizedFile(t, filepath.Join(dir, "file"), 10, time.Now())
	writeSizedFile(t, filepath.Join(locked, "file"), 10, time.Now())
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	scanners, totals := allScanners(t)
	maps.Copy(scanners, totals)
	for name, scan := range scanners {
		if res, err := scan(dir); err != nil || res.TotalBytes != 10 {
			t.Errorf("%s: got %d bytes, %v, want 10", name, res.TotalBytes, err)
		}
	}
}
