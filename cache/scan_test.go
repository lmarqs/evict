package cache

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileEntryJSONHasOnlyItsPublicFields(t *testing.T) {
	data, err := json.Marshal(FileEntry{Path: "a", Size: 1, HasID: true})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"Path":"a","Size":1,"LastAccess":"0001-01-01T00:00:00Z"}`; string(data) != want {
		t.Errorf("got %s, want %s", data, want)
	}
}

func TestAFailedWalkNamesTheDirectoryOnce(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir()) // the walk names the directory without links
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	// Deeper than the longest path that the system opens, which fails the walk with no permission error.
	if err := root.MkdirAll(strings.Repeat(strings.Repeat("d", 200)+"/", 25), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, scan := range map[string]func(string) (ScanResult, error){
		"Scan": Scan, "ScanTotals": ScanTotals, "scanPortable": scanPortable,
	} {
		if _, err := scan(dir); err == nil || strings.Count(err.Error(), dir) != 1 {
			t.Errorf("%s: error %v, want one that names %s once", name, err, dir)
		}
	}
}
