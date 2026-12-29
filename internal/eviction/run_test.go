package eviction

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"
)

// fakes stands in for the disk, the native commands and the index, and logs what each is asked to change.
type fakes struct {
	sizes     map[string]int64 // the directories that exist
	broken    string           // the directory that cannot be read
	installed []string
	fails     string // the native command that fails
	log       []string
}

var errBroken = errors.New("broken")

func (f *fakes) logf(format string, args ...any) { f.log = append(f.log, fmt.Sprintf(format, args...)) }

func (f *fakes) Size(dir string) (int64, bool, error) {
	if dir == f.broken {
		return 0, false, errBroken
	}
	bytes, ok := f.sizes[dir]
	return bytes, ok, nil
}

func (f *fakes) Evict(dir string, limits Limits, dryRun bool) (Outcome, error) {
	if dir == f.broken {
		return Outcome{}, errBroken
	}
	f.logf("evict %s age=%s min=%s bytes=%d dry=%v", dir, limits.MaxAge, limits.MinAge, limits.MaxBytes, dryRun)
	_, ok := f.sizes[dir]
	return Outcome{Exists: ok, AfterBytes: 5}, nil
}

func (f *fakes) Installed(name string) bool { return slices.Contains(f.installed, name) }

func (f *fakes) Run(command []string) error {
	f.logf("run %s", ShellLine(command))
	if command[0] == f.fails {
		return errBroken
	}
	return nil
}

func (f *fakes) Record(dir string, bytes int64) { f.logf("record %s %d", dir, bytes) }
func (f *fakes) Forget(dir string)              { f.logf("forget %s", dir) }

func TestRun(t *testing.T) {
	files := Target{Name: "files", Dir: "/c", MaxAge: time.Hour, MinAge: 2 * time.Hour, MaxBytes: 10}
	native := Target{Name: "native", Dir: "/c", MaxBytes: 10, PruneCmd: []string{"uv", "cache", "prune"}, IsDirOnly: true}
	unlimited := native
	unlimited.MaxBytes = 0

	for name, tc := range map[string]struct {
		target  Target
		opts    Options
		size    int64 // of /c; negative when it is missing
		broken  bool
		missing bool // the native command is not installed
		fails   bool
		log     []string
		results int
		err     error
	}{
		"files":                     {target: files, log: []string{"evict /c age=1h0m0s min=2h0m0s bytes=10 dry=false", "record /c 5", "finished"}, results: 1},
		"files, dry":                {target: files, opts: Options{DryRun: true}, log: []string{"evict /c age=1h0m0s min=2h0m0s bytes=10 dry=true", "finished"}, results: 1},
		"files, other age":          {target: files, opts: Options{MaxAge: time.Minute}, log: []string{"evict /c age=1m0s min=2h0m0s bytes=10 dry=false", "record /c 5", "finished"}, results: 1},
		"files, missing":            {target: files, size: -1, log: []string{"evict /c age=1h0m0s min=2h0m0s bytes=10 dry=false"}},
		"files, broken":             {target: files, broken: true, log: []string{"finished", "forget /c"}, results: 1, err: errBroken},
		"native":                    {target: native, size: 11, log: []string{"started", "run uv cache prune", "forget /c", "finished"}, results: 1},
		"native, dry":               {target: native, size: 11, opts: Options{DryRun: true}, log: []string{"started"}, results: 1},
		"native, at the limit":      {target: native, size: 10},
		"native, at the limit, dry": {target: native, size: 10, opts: Options{DryRun: true}},
		"native, no limit":          {target: unlimited, size: 0, log: []string{"started", "run uv cache prune", "forget /c", "finished"}, results: 1},
		"native, no limit, dry":     {target: unlimited, size: 0, opts: Options{DryRun: true}, log: []string{"started"}, results: 1},
		"native, no limit, missing": {target: unlimited, size: -1},
		"native, no limit, broken":  {target: unlimited, broken: true, log: []string{"finished"}, results: 1, err: errBroken},
		"native, missing":           {target: native, size: -1},
		"native, no binary":         {target: native, size: 11, missing: true},
		"native, fails":             {target: native, size: 11, fails: true, log: []string{"started", "run uv cache prune", "finished", "forget /c"}, results: 1, err: errBroken},
		"native, broken":            {target: native, broken: true, log: []string{"finished"}, results: 1, err: errBroken},
		"native, broken, dry":       {target: native, opts: Options{DryRun: true}, broken: true, log: []string{"finished"}, results: 1, err: errBroken},
		"native, broken, no binary": {target: native, broken: true, missing: true, log: []string{"finished"}, results: 1, err: errBroken},
	} {
		t.Run(name, func(t *testing.T) {
			f := &fakes{sizes: map[string]int64{"/c": tc.size}, installed: []string{"uv"}}
			if tc.size < 0 {
				delete(f.sizes, "/c")
			}
			if tc.broken {
				f.broken = "/c"
			}
			if tc.missing {
				f.installed = nil
			}
			if tc.fails {
				f.fails = tc.target.PruneCmd[0]
			}
			results := Runner{
				Caches: f, Commands: f, Index: f,
				Started:  func(Result) { f.logf("started") },
				Finished: func(Result) { f.logf("finished") },
			}.Run([]Target{tc.target}, tc.opts)

			if !slices.Equal(f.log, tc.log) {
				t.Errorf("did %q\nwant %q", f.log, tc.log)
			}
			if len(results) != tc.results {
				t.Fatalf("%d results, want %d", len(results), tc.results)
			}
			if tc.results == 1 && !errors.Is(results[0].Err, tc.err) {
				t.Errorf("error %v, want %v", results[0].Err, tc.err)
			}
		})
	}
}

func TestRunGoesOnAfterAFailure(t *testing.T) {
	f := &fakes{sizes: map[string]int64{"/ok": 1, "/bad": 1}, broken: "/bad"}
	results := Runner{
		Caches: f, Commands: f, Index: f,
		Started: func(Result) {}, Finished: func(Result) {},
	}.
		Run([]Target{{Name: "bad", Dir: "/bad"}, {Name: "ok", Dir: "/ok"}}, Options{})
	if len(results) != 2 || results[0].Err == nil || results[1].Err != nil {
		t.Errorf("got %+v, want a failure and then a success", results)
	}
}

func TestRunFix(t *testing.T) {
	uv := []string{"uv", "cache", "prune"}
	files := func(dir string) Target { return Target{Dir: dir, MaxBytes: 10} }
	native := func(dir string) Target { return Target{Dir: dir, MaxBytes: 10, PruneCmd: uv, IsDirOnly: true} }
	missingBinary := native("/over")
	missingBinary.PruneCmd = []string{"absent"}
	unlimited := native("/over")
	unlimited.MaxBytes = 0
	evicts, starts := "evict /over age=0s min=0s bytes=10 dry=false", "run uv cache prune"

	for name, tc := range map[string]struct {
		targets []Target
		log     []string
		errs    []bool // of each result
	}{
		"files, over":          {[]Target{files("/over")}, []string{"forget /over", evicts, "record /over 5"}, []bool{false}},
		"files, at the limit":  {[]Target{files("/at")}, []string{"forget /at"}, nil},
		"files, broken":        {[]Target{files("/broken")}, []string{"forget /broken"}, []bool{true}},
		"native, over":         {[]Target{native("/over")}, []string{"forget /over", starts, "forget /over"}, []bool{false}},
		"native, at the limit": {[]Target{native("/at")}, []string{"forget /at"}, nil},
		"native, no limit":     {[]Target{unlimited}, []string{"forget /over"}, nil},
		"native, missing":      {[]Target{native("/missing")}, []string{"forget /missing"}, nil},
		"native, broken":       {[]Target{native("/broken")}, []string{"forget /broken"}, []bool{true}},
		"native, no binary":    {[]Target{missingBinary}, []string{"forget /over", "run absent", "forget /over"}, []bool{true}},
		"shared":               {[]Target{native("/over"), native("/over2")}, []string{"forget /over", starts, "forget /over", "forget /over2"}, []bool{false}},
		"shared, under first":  {[]Target{native("/at"), native("/over")}, []string{"forget /at", "forget /over", starts, "forget /over"}, []bool{false}},
	} {
		t.Run(name, func(t *testing.T) {
			f := &fakes{
				sizes:     map[string]int64{"/over": 11, "/over2": 11, "/at": 10, "/broken": 11},
				broken:    "/broken",
				installed: []string{"uv"},
				fails:     "absent",
			}
			results := Runner{
				Caches: f, Commands: f, Index: f,
				Started: func(Result) {}, Finished: func(Result) {},
			}.Run(tc.targets, Options{Fix: true})
			var errs []bool
			for _, r := range results {
				errs = append(errs, r.Err != nil)
			}
			if !slices.Equal(f.log, tc.log) || !slices.Equal(errs, tc.errs) {
				t.Errorf("did %q with the errors %v\nwant %q with %v", f.log, errs, tc.log, tc.errs)
			}
		})
	}
}
