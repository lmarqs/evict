package eviction

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestImports(t *testing.T) {
	allowed := []string{"cmp", "errors", "fmt", "maps", "path", "slices", "strings", "time"}
	out, err := exec.Command("go", "list", "-f", `{{join .Imports "\n"}}`, ".").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	for _, imported := range strings.Fields(string(out)) {
		if !slices.Contains(allowed, imported) {
			t.Errorf("internal/eviction imports %q, allowed are %q", imported, allowed)
		}
	}
}
