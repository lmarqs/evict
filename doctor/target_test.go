package doctor

import (
	"slices"
	"testing"

	"github.com/alexrios/evict/cache"
	"github.com/alexrios/evict/paths"
)

func TestCheckTargetSuggestsACommandToPaste(t *testing.T) {
	target := paths.Target{
		Name: "go-mod", Dir: "/a b", MaxBytes: 1, IsDirOnly: true,
		PruneCmd: []string{"env", "GOMODCACHE=/a b", "go", "clean", "-modcache"},
	}
	got, ok := CheckTarget(target, cache.ScanResult{Exists: true, TotalBytes: 2}, nil)
	if want := "run: env 'GOMODCACHE=/a b' go clean -modcache"; !ok || got.Suggestion != want {
		t.Errorf("suggests %q, want %q", got.Suggestion, want)
	}
	if !slices.Equal(got.FixCmd, target.PruneCmd) {
		t.Errorf("FixCmd is %q, want %q", got.FixCmd, target.PruneCmd)
	}
}
