package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/thebanri/limoni"

	"github.com/alexrios/evict/internal/eviction"
	"github.com/alexrios/evict/paths"
)

func TestKeysPruneTheSelectedTarget(t *testing.T) {
	uv, npm := paths.Target{Name: "uv"}, paths.Target{Name: "npm"}
	for _, tc := range []struct {
		key    rune
		dryRun bool
		status string
	}{
		{'d', true, "npm (dry-run): would reclaim 0 B (0 files)"},
		{'D', true, "npm (dry-run): would reclaim 0 B (0 files)"},
		{'x', false, "npm: reclaimed 0 B (0 files)"},
		{'X', false, "npm: reclaimed 0 B (0 files)"},
	} {
		type call struct {
			name   string
			dryRun bool
		}
		var calls []call
		m := &model{
			rows:   []cacheRow{{target: uv}, {target: npm}},
			cursor: 1,
			prune: func(t paths.Target, dryRun bool) (eviction.Result, bool) {
				calls = append(calls, call{t.Name, dryRun})
				return eviction.Result{Target: t}, true
			},
		}
		update := m.Update(limoni.KeyPressMsg{Key: limoni.KeyEvent{Type: limoni.KeyRune, Ch: tc.key}})
		if len(update.Commands) != 1 {
			t.Fatalf("%c: %d commands, want 1", tc.key, len(update.Commands))
		}
		msg, _ := update.Commands[0](context.Background()).(refreshMsg)
		if want := []call{{"npm", tc.dryRun}}; !slices.Equal(calls, want) {
			t.Errorf("%c: pruned %+v, want %+v", tc.key, calls, want)
		}
		if msg.statusLine != tc.status {
			t.Errorf("%c: status %q, want %q", tc.key, msg.statusLine, tc.status)
		}
	}
}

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
		{uv, eviction.Result{}, false, false, "uv: nothing to do (missing or under its limit)."},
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

func TestAPartlyUnreadableCacheKeepsItsSize(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(dir, "locked")
	if err := os.Mkdir(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	if err := os.WriteFile(filepath.Join(dir, "file"), make([]byte, 100), 0o644); err != nil {
		t.Fatal(err)
	}

	snapshot := collectSnapshot([]paths.Target{{Name: "part", Dir: dir}, {Name: "whole", Dir: locked}}, nil, false, "")
	m := &model{rows: snapshot.rows, cursor: -1}
	var got [][]string
	for line := range strings.Lines(m.renderCaches()) {
		got = append(got, strings.Fields(line))
	}
	want := [][]string{
		{"TARGET", "SIZE", "LIMIT", "STATE", "PATH"},
		{"part", "100", "B", "0", "B", "ERR", dir},
		{"whole", "?", "0", "B", "ERR", "cannot", "read", locked + ":", "permission", "denied"},
	}
	if !slices.EqualFunc(got, want, slices.Equal) || snapshot.totalBytes != 100 {
		t.Errorf("total %d, want 100; got rows %q\nwant %q", snapshot.totalBytes, got, want)
	}
	if len(snapshot.findings) != 2 || !strings.Contains(snapshot.findings[0].Message, "cannot read "+locked) {
		t.Errorf("findings %+v, want the reason", snapshot.findings)
	}
}
