package tui

import (
	"errors"
	"testing"

	"github.com/alexrios/evict/internal/eviction"
	"github.com/alexrios/evict/paths"
)

func TestDescribe(t *testing.T) {
	uv := paths.Target{Name: "uv", PruneCmd: []string{"uv", "cache", "prune"}, IsDirOnly: true}
	npm := paths.Target{Name: "npm"}
	command := eviction.Result{Target: uv, Command: uv.PruneCmd}
	files := eviction.Result{Target: npm, Outcome: eviction.Outcome{Exists: true, ReclaimedBytes: 1024, RemovedFiles: 2}}

	for _, tc := range []struct {
		target paths.Target
		result eviction.Result
		ran    bool
		dryRun bool
		want   string
	}{
		{uv, eviction.Result{}, false, false, "uv: nothing to do (missing, under its limit, or its command is not installed)."},
		{uv, command, true, true, "uv (dry-run): would run `uv cache prune`"},
		{uv, command, true, false, "uv: ran `uv cache prune`"},
		{uv, eviction.Result{Target: uv, Command: uv.PruneCmd, Err: errors.New("locked")}, true, false, "uv failed: locked"},
		{npm, files, true, true, "npm (dry-run): would reclaim 1.0 KiB (2 files)"},
		{npm, files, true, false, "npm: reclaimed 1.0 KiB (2 files)"},
		{npm, eviction.Result{Target: npm, Err: errors.New("denied")}, true, false, "npm prune warning: denied"},
	} {
		if got := describe(tc.target, tc.result, tc.ran, tc.dryRun); got != tc.want {
			t.Errorf("got  %q\nwant %q", got, tc.want)
		}
	}
}
