package main

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestMain gives an evict that starts itself its command line. It would start all tests again otherwise.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "run" {
		main()
		return
	}
	os.Exit(m.Run())
}

// fixTarget is one [[target]] of a doctor --fix test.
type fixTarget struct {
	name, dir, maxSize string
	command            string // of a native target
}

// fixConfig writes a configuration that starts with top. Its files are never too recent to delete.
func fixConfig(t *testing.T, f runFixture, top string, targets ...fixTarget) string {
	t.Helper()
	var config strings.Builder
	config.WriteString("mode = \"replace\"\n" + top)
	for _, target := range targets {
		fmt.Fprintf(&config, "[[target]]\nname = %q\npath = %q\nmin_age = \"0\"\nmax_age = \"30d\"\nmax_size = %q\n",
			target.name, filepath.Join(f.dir, target.dir), target.maxSize)
		if target.command != "" {
			fmt.Fprintf(&config, "prune_cmd = [%q]\n", target.command)
		}
	}
	path := filepath.Join(f.dir, "fix.toml")
	writeFile(t, path, config.String(), 0o644)
	return path
}

// doctorFix returns the exit code and the report of evict doctor --fix --json.
func doctorFix(t *testing.T, config string) (int, doctorFixReportJSON) {
	t.Helper()
	code, stdout, stderr := capture(t, func() int { return cmdDoctor([]string{"--fix", "--json", "--config", config}) })
	var report doctorFixReportJSON
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("stdout is not only the JSON: %v: %s%s", err, stdout, stderr)
	}
	return code, report
}

func TestDoctorFixLeavesACacheUnderItsLimit(t *testing.T) {
	f := newRunFixture(t)
	starts := countStarts(t, f)
	config := fixConfig(t, f, "",
		fixTarget{name: "files", dir: "files", maxSize: "2000B"},
		fixTarget{name: "aged", dir: "aged", maxSize: "1MiB"},
		fixTarget{name: "native", dir: "tidy", maxSize: "1MiB", command: "count"},
	)
	code, report := doctorFix(t, config)
	want := []doctorFixResultJSON{{Name: "cache:files", Command: "evict run --config " + config, OK: true}}
	if code != 0 || !slices.Equal(report.Fixes, want) || report.Executed != 1 || report.Failed != 0 {
		t.Errorf("exit %d, %+v, want 0 and only %+v", code, report, want)
	}
	if n := starts(); n != 0 {
		t.Errorf("the command of the cache under its limit started %d times", n)
	}
	left := f.files(t)
	if strings.Contains(left, "files/aged") || !strings.Contains(left, "files/newest") {
		t.Errorf("the cache over its limit was not trimmed: %s", left)
	}
	if !strings.Contains(left, "aged/old") {
		t.Errorf("the cache under its limit lost a file: %s", left)
	}
}

func TestDoctorFixStartsACommandOnce(t *testing.T) {
	files := fixTarget{name: "files", dir: "files", maxSize: "2000B"}
	native := fixTarget{name: "native", dir: "tidy", maxSize: "1B", command: "count"}
	shared := fixTarget{name: "shared", dir: "fail", maxSize: "1B", command: "count"}
	refused := fixTarget{name: "refused", dir: "home", maxSize: "1B", command: "count"}
	for name, tc := range map[string]struct {
		targets []fixTarget
		fixes   int
		failed  int
	}{
		"after a file cache":    {[]fixTarget{files, native}, 2, 0},
		"before a file cache":   {[]fixTarget{native, files}, 2, 0},
		"shared":                {[]fixTarget{native, shared}, 1, 0},
		"shared, refused first": {[]fixTarget{refused, native, shared}, 2, 1},
		"shared, refused last":  {[]fixTarget{native, shared, refused}, 2, 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRunFixture(t)
			starts := countStarts(t, f)
			writeFile(t, filepath.Join(f.dir, "home", "notes"), "0123456789", 0o644)
			code, report := doctorFix(t, fixConfig(t, f, "", tc.targets...))
			if code != min(tc.failed, 1) || len(report.Fixes) != tc.fixes || report.Failed != tc.failed || report.Executed != tc.fixes-tc.failed {
				t.Errorf("exit %d, %+v, want %d fixes of which %d failed", code, report, tc.fixes, tc.failed)
			}
			if n := starts(); n != 1 {
				t.Errorf("the command started %d times, want once", n)
			}
		})
	}
}

func TestDoctorFixReportsAFailedCommand(t *testing.T) {
	for command, message := range map[string]string{"fail": "exit status 3", "not-installed": "executable file not found"} {
		f := newRunFixture(t)
		config := fixConfig(t, f, "", fixTarget{name: "native", dir: "tidy", maxSize: "1B", command: command})
		code, report := doctorFix(t, config)
		if code != 1 || report.Failed != 1 || report.Executed != 1 || len(report.Fixes) != 1 {
			t.Fatalf("%s: exit %d, %+v, want 1 and one failure", command, code, report)
		}
		if fix := report.Fixes[0]; fix.OK || fix.Command != command || !strings.Contains(fix.Error, message) {
			t.Errorf("%s: got %+v, want the error %q", command, fix, message)
		}
		code, out := combinedOutput(t, func() int { return cmdDoctor([]string{"--fix", "--config", config}) })
		if code != 1 || !strings.Contains(out, "[FAIL] cache:native   "+command+": ") || !strings.Contains(out, "1 of 1 fix(es) failed.") {
			t.Errorf("%s: exit %d, want 1 and the failure: %s", command, code, out)
		}
	}
}

// A refused file cache is a failed fix only when doctor warns about it.
func TestDoctorFixRefusesAFileCache(t *testing.T) {
	for maxSize, failed := range map[string]int{"1B": 1, "1GiB": 0} {
		f := newRunFixture(t)
		config := fixConfig(t, f, "", fixTarget{name: "all", dir: "", maxSize: maxSize})
		before := f.files(t)
		code, report := doctorFix(t, config)
		if code != failed || report.Failed != failed || len(report.Fixes) != failed {
			t.Errorf("%s: exit %d, %+v, want %d failures", maxSize, code, report, failed)
		}
		if failed == 1 && (!strings.HasPrefix(report.Fixes[0].Error, "refused: ") || report.Fixes[0].Command != "evict run --config "+config) {
			t.Errorf("%s: got %+v, want a refusal", maxSize, report.Fixes[0])
		}
		if after := f.files(t); after != before {
			t.Errorf("%s: files went from %s to %s", maxSize, before, after)
		}
	}
}

func TestDoctorFixAcceptsFilesInUse(t *testing.T) {
	f := newRunFixture(t)
	config := filepath.Join(f.dir, "in-use.toml")
	writeFile(t, config, fmt.Sprintf("mode = \"replace\"\n[[target]]\nname = \"under\"\npath = %q\nmax_size = \"1B\"\n", filepath.Join(f.dir, "under")), 0o644)
	code, report := doctorFix(t, config)
	if code != 0 || len(report.Fixes) != 1 || !report.Fixes[0].OK || report.Failed != 0 {
		t.Errorf("exit %d, %+v, want 0 and one fix", code, report)
	}
	if left := f.files(t); !strings.Contains(left, "under/kept") {
		t.Errorf("the file in use is gone: %s", left)
	}
}

func TestDoctorFixCountsAllocatedDiskSpace(t *testing.T) {
	for top, fixes := range map[string]int{"": 1, "size = \"allocated\"\n": 0} {
		f := newRunFixture(t)
		sparse := filepath.Join(f.dir, "holes", "sparse")
		writeFile(t, sparse, "", 0o644)
		if err := os.Truncate(sparse, 1<<20); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-10 * time.Hour)
		if err := os.Chtimes(sparse, old, old); err != nil {
			t.Fatal(err)
		}
		code, report := doctorFix(t, fixConfig(t, f, top, fixTarget{name: "holes", dir: "holes", maxSize: "512KiB"}))
		if code != 0 || len(report.Fixes) != fixes {
			t.Errorf("%q: exit %d, %+v, want 0 and %d fixes", top, code, report, fixes)
		}
		if _, err := os.Stat(sparse); (err == nil) != (fixes == 0) {
			t.Errorf("%q: stat %v, want the file to stay only when nothing is fixed", top, err)
		}
	}
}

// The cache shrank since the snapshot, so that only the index still has it over its limit.
func TestDoctorFixForgetsTheOldSizeOfACacheItLeaves(t *testing.T) {
	for _, command := range []string{"", "tidy"} {
		t.Run("command "+command, func(t *testing.T) {
			f := newRunFixture(t)
			config := fixConfig(t, f, "", fixTarget{name: "shrunk", dir: "shrunk", maxSize: "10B", command: command})
			file := filepath.Join(f.dir, "shrunk", "x")
			doctorCached := func() (int, string) {
				return combinedOutput(t, func() int { return cmdDoctor([]string{"--cached", "--config", config}) })
			}

			writeFile(t, file, strings.Repeat("x", 16), 0o644)
			if code, out := doctorCached(); code != 1 || !strings.Contains(out, "is 16 B (limit 10 B)") {
				t.Fatalf("exit %d, want 1 and a warning at 16 B: %s", code, out)
			}
			writeFile(t, file, strings.Repeat("x", 5), 0o644)
			if code, report := doctorFix(t, config); code != 0 || len(report.Fixes) != 0 {
				t.Errorf("exit %d, %+v, want 0 and no fix", code, report)
			}
			if code, out := doctorCached(); code != 0 || !strings.Contains(out, "is 5 B (limit 10 B)") {
				t.Errorf("exit %d, want 0 and 5 B: %s", code, out)
			}
		})
	}
}
