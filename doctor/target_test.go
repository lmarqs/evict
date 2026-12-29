package doctor

import (
	"slices"
	"testing"

	"github.com/alexrios/evict/cache"
	"github.com/alexrios/evict/paths"
)

func TestCheckTargetSuggestsACommandWithItsVariables(t *testing.T) {
	target := paths.Target{
		Name: "go-mod", Dir: "/a b", MaxBytes: 1, IsDirOnly: true,
		PruneCmd: []string{"go", "clean", "-modcache"}, PruneEnv: map[string]string{"GOMODCACHE": "/a b"},
	}
	got, ok := CheckTarget(target, cache.ScanResult{Exists: true, TotalBytes: 2}, nil)
	if want := "run: env 'GOMODCACHE=/a b' go clean -modcache"; !ok || got.Suggestion != want {
		t.Errorf("suggests %q, want %q", got.Suggestion, want)
	}
	if want := []string{"env", "GOMODCACHE=/a b", "go", "clean", "-modcache"}; !slices.Equal(got.FixCmd, want) {
		t.Errorf("FixCmd is %q, want %q", got.FixCmd, want)
	}
}
