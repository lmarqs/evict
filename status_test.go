package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alexrios/evict/cache"
	"github.com/alexrios/evict/index"
)

// Without a daemon nothing keeps the index current, so status has to scan.
func TestStatusReflectsDiskWithoutDaemon(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(tmp, "rt"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(tmp, "cache"))

	cacheDir := filepath.Join(tmp, "mycache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "a.bin"), make([]byte, 100), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(tmp, "config.toml")
	if err := os.WriteFile(cfg, []byte(`
mode = "replace"
[[target]]
name = "mycache"
path = "`+cacheDir+`"
max_size = "1MiB"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	_, out1, _ := capture(t, func() int {
		return cmdStatus([]string{"--json", "--config", cfg})
	})
	if !strings.Contains(out1, `"bytes":100`) {
		t.Fatalf("expected 100 bytes on first status, got %s", out1)
	}

	// Mutate disk without running --fresh.
	if err := os.WriteFile(filepath.Join(cacheDir, "b.bin"), make([]byte, 250), 0o644); err != nil {
		t.Fatal(err)
	}
	_, out2, _ := capture(t, func() int {
		return cmdStatus([]string{"--json", "--config", cfg})
	})
	if !strings.Contains(out2, `"bytes":350`) {
		t.Fatalf("expected 350 bytes on second status (no stale index), got %s", out2)
	}
}

// An index or a daemon from an older evict knows no allocated size: that is a reason to scan, not a size of 0.
func TestStatusScansForAnUnknownAllocatedSize(t *testing.T) {
	f := newRunFixture(t)
	dir := filepath.Join(f.dir, "under")
	config := filepath.Join(f.dir, "allocated.toml")
	writeFile(t, config, "mode = \"replace\"\nsize = \"allocated\"\n[[target]]\nname = \"under\"\npath = \""+dir+"\"\n", 0o644)

	// ZFS allocates some seconds after a write, so only a status between two equal scans counts.
	for range 10 {
		if err := index.UpdateTarget(index.DefaultIndexPath(), dir, cache.ScanResult{Exists: true, TotalBytes: 1000}, time.Now()); err != nil {
			t.Fatal(err)
		}
		before, err := cache.ScanTotals(dir)
		if err != nil {
			t.Fatal(err)
		}
		code, stdout, stderr := capture(t, func() int { return cmdStatus([]string{"--cached", "--json", "--config", config}) })
		after, err := cache.ScanTotals(dir)
		if err != nil {
			t.Fatal(err)
		}
		if before.AllocatedBytes != after.AllocatedBytes {
			time.Sleep(time.Second)
			continue
		}
		if want := fmt.Sprintf(`"bytes":%d,`, after.AllocatedBytes); after.AllocatedBytes == 0 || !strings.Contains(stdout, want) {
			t.Errorf("exit %d, want %s in %s%s", code, want, stdout, stderr)
		}
		return
	}
	t.Fatal("the allocated size never settled")
}
