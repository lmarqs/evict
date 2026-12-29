package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// unreadableConfig lists a cache of which dir, itself or its subdirectory, cannot be read, and then a healthy one.
func unreadableConfig(t *testing.T, locked string) (dir, config string) {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	dir, err := filepath.EvalSymlinks(newRunFixture(t).dir) // the scan names a subdirectory without links
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-10 * time.Hour)
	for _, name := range []string{"bad/file", "bad/sub/file", "good/file"} {
		path := filepath.Join(dir, name)
		writeFile(t, path, strings.Repeat("x", 1000), 0o644)
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	config = filepath.Join(dir, "two.toml")
	writeFile(t, config, strings.ReplaceAll(`
[[target]]
name = "bad"
path = "DIR/bad"
max_size = "100B"
[[target]]
name = "good"
path = "DIR/good"
max_size = "100B"
`, "DIR", dir), 0o644)
	path := filepath.Join(dir, locked)
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o755) })
	return dir, config
}

func TestACacheThatCannotBeReadIsReported(t *testing.T) {
	const whole, part = "bad", "bad/sub"
	for name, tc := range map[string]struct {
		locked string
		run    func(args []string) int
		args   []string
		code   int
		want   string
	}{
		"run, whole": {whole, cmdRun, nil, 1, `[WARN] bad        cannot read DIR/bad: permission denied
[OK]   good       reclaimed 1000 B (1 files, 1000 B -> 0 B)

Reclaimed 1000 B across file-evicted caches.
`},
		"run, part": {part, cmdRun, nil, 1, `[OK]   bad        reclaimed 1000 B (1 files, 1000 B -> 0 B)
[WARN] bad        cannot read DIR/bad/sub: permission denied; its size is not counted
[OK]   good       reclaimed 1000 B (1 files, 1000 B -> 0 B)

Reclaimed 2.0 KiB across file-evicted caches.
`},
		"run --dry-run, whole": {whole, cmdRun, []string{"--dry-run"}, 1, `[WARN] bad        cannot read DIR/bad: permission denied
[OK]   good       would reclaim 1000 B (1 files, 1000 B -> 0 B)

Would reclaim 1000 B across file-evicted caches.
`},
		"run --dry-run, part": {part, cmdRun, []string{"--dry-run"}, 1, `[OK]   bad        would reclaim 1000 B (1 files, 1000 B -> 0 B)
[WARN] bad        cannot read DIR/bad/sub: permission denied; its size is not counted
[OK]   good       would reclaim 1000 B (1 files, 1000 B -> 0 B)

Would reclaim 2.0 KiB across file-evicted caches.
`},
		"run --json, whole": {whole, cmdRun, []string{"--json"}, 1, `{"dryRun":false,"results":[` +
			`{"name":"bad","path":"DIR/bad","mode":"evict","beforeBytes":0,"afterBytes":0,"reclaimedBytes":0,"removedFiles":0,` +
			`"error":"cannot read DIR/bad: permission denied"},` +
			`{"name":"good","path":"DIR/good","mode":"evict","beforeBytes":1000,"afterBytes":0,"reclaimedBytes":1000,"removedFiles":1}],` +
			`"totalReclaimedBytes":1000,"totalReclaimed":"1000 B"}
`},
		"run --json, part": {part, cmdRun, []string{"--json"}, 1, `{"dryRun":false,"results":[` +
			`{"name":"bad","path":"DIR/bad","mode":"evict","beforeBytes":1000,"afterBytes":0,"reclaimedBytes":1000,"removedFiles":1,` +
			`"error":"cannot read DIR/bad/sub: permission denied; its size is not counted"},` +
			`{"name":"good","path":"DIR/good","mode":"evict","beforeBytes":1000,"afterBytes":0,"reclaimedBytes":1000,"removedFiles":1}],` +
			`"totalReclaimedBytes":2000,"totalReclaimed":"2.0 KiB"}
`},
		"status, whole": {whole, cmdStatus, []string{"--fresh"}, 0, `warn: bad: cannot read DIR/bad: permission denied
TARGET           SIZE      LIMIT  PATH
good           1000 B      100 B  DIR/good
TOTAL          1000 B
`},
		"status, part": {part, cmdStatus, []string{"--fresh"}, 0, `warn: bad: cannot read DIR/bad/sub: permission denied; its size is not counted
TARGET           SIZE      LIMIT  PATH
bad            1000 B      100 B  DIR/bad
good           1000 B      100 B  DIR/good
TOTAL         2.0 KiB
`},
		"doctor, whole": {whole, cmdDoctor, []string{"--fresh"}, 1, `[WARN] cache:bad      cannot read DIR/bad: permission denied
[WARN] cache:good     DIR/good is 1000 B (limit 100 B)
       -> run: evict run

2 warning(s) found.
`},
		"doctor, part": {part, cmdDoctor, []string{"--fresh"}, 1, `[WARN] cache:bad      DIR/bad is 1000 B (limit 100 B); cannot read DIR/bad/sub: permission denied; its size is not counted
       -> run: evict run
[WARN] cache:good     DIR/good is 1000 B (limit 100 B)
       -> run: evict run

2 warning(s) found.
`},
		"doctor --fix, whole": {whole, cmdDoctor, []string{"--fix"}, 1, `[FAIL] cache:bad      evict run --config DIR/two.toml: cannot read DIR/bad: permission denied
[OK]   good       reclaimed 1000 B (1 files, 1000 B -> 0 B)
[OK  ] cache:good     evict run --config DIR/two.toml

1 of 2 fix(es) failed.
`},
		"doctor --fix, part": {part, cmdDoctor, []string{"--fix"}, 1, `[FAIL] cache:bad      evict run --config DIR/two.toml: cannot read DIR/bad/sub: permission denied; its size is not counted
[OK]   good       reclaimed 1000 B (1 files, 1000 B -> 0 B)
[OK  ] cache:good     evict run --config DIR/two.toml

1 of 2 fix(es) failed.
`},
	} {
		t.Run(name, func(t *testing.T) {
			dir, config := unreadableConfig(t, tc.locked)
			code, out := combinedOutput(t, func() int { return tc.run(append(tc.args, "--config", config)) })
			if got := strings.ReplaceAll(out, dir, "DIR"); code != tc.code || got != tc.want {
				t.Errorf("exit %d, want %d; got\n%s\nwant\n%s", code, tc.code, got, tc.want)
			}
		})
	}
}
