package doctor

import (
	"slices"
	"syscall"
	"testing"

	"github.com/alexrios/evict/cache"
	"github.com/alexrios/evict/internal/eviction"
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

func TestCheckTargetReportsWhatCannotBeRead(t *testing.T) {
	target := paths.Target{Name: "pip", Dir: "/c", MaxBytes: 10}
	part := eviction.UnreadableError{Dir: "/c/a", Err: syscall.EACCES}
	whole := eviction.UnreadableError{Dir: "/c", Whole: true, Err: syscall.EACCES}
	for name, tc := range map[string]struct {
		scan       cache.ScanResult
		err        error
		message    string
		suggestion string
	}{
		"whole": {cache.ScanResult{}, whole, "cannot read /c: permission denied", ""},
		"part, at the limit": {cache.ScanResult{Exists: true, TotalBytes: 10}, part,
			"/c is 10 B (limit 10 B); cannot read /c/a: permission denied; its size is not counted", ""},
		"part, over the limit": {cache.ScanResult{Exists: true, TotalBytes: 11}, part,
			"/c is 11 B (limit 10 B); cannot read /c/a: permission denied; its size is not counted", "run: evict run"},
	} {
		got, ok := CheckTarget(target, tc.scan, tc.err)
		if !ok || got.Name != "cache:pip" || got.Status != StatusWarn || got.Message != tc.message || got.Suggestion != tc.suggestion {
			t.Errorf("%s: got %+v, want a warning %q that suggests %q", name, got, tc.message, tc.suggestion)
		}
	}
}
