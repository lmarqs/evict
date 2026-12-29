package eviction

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakes stands in for the disk, the native commands and the index, and logs what each is asked to change.
type fakes struct {
	sizes       map[string]int64  // the directories that exist
	links       map[string]string // where the links lead
	broken      string            // the directory that cannot be read
	unscannable string            // the directory that is there but whose size cannot be told
	vanishes    string            // the directory that is gone once it was resolved
	dangling    string            // the link whose target is missing
	installed   []string
	fails       string // the native command that fails
	checked     []string
	log         []string
}

var errBroken = errors.New("broken")

func (f *fakes) logf(format string, args ...any) { f.log = append(f.log, fmt.Sprintf(format, args...)) }

func (f *fakes) Check(dir string) (bool, error) {
	if dir == f.broken {
		return false, errBroken
	}
	_, ok := f.sizes[dir]
	return ok, nil
}

// Resolve cannot look at /locked, and neither can Same.
func (f *fakes) Resolve(dir string) (string, bool, error) {
	if dir == "/locked" {
		return "", false, errBroken
	}
	dir = path.Clean(dir)
	if to, ok := f.links[dir]; ok {
		dir = to
	}
	_, exists := f.sizes[dir]
	return dir, exists || dir == f.vanishes, nil
}

func (f *fakes) CheckLink(dir string) error {
	if dir == f.dangling {
		return errBroken
	}
	return nil
}

func (f *fakes) Same(a, b string) (bool, error) {
	f.checked = append(f.checked, a)
	if a == "/locked" || b == "/locked" {
		return false, errBroken
	}
	return a == b, nil
}

func (f *fakes) Size(dir string) (int64, bool, error) {
	if dir == f.broken || dir == f.unscannable {
		return 0, false, errBroken
	}
	if dir == f.vanishes {
		return 100, true, nil
	}
	dir = path.Clean(dir)
	if to, ok := f.links[dir]; ok {
		dir = to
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
		"files, missing":            {target: files, size: -1},
		"files, broken":             {target: files, broken: true, log: []string{"finished", "forget /c"}, results: 1, err: errBroken},
		"native":                    {target: native, size: 11, log: []string{"started", "run uv cache prune", "forget /c", "finished"}, results: 1},
		"native, dry":               {target: native, size: 11, opts: Options{DryRun: true}, log: []string{"started"}, results: 1},
		"native, at the limit":      {target: native, size: 10},
		"native, at the limit, dry": {target: native, size: 10, opts: Options{DryRun: true}},
		"native, no limit":          {target: unlimited, size: 1 << 40},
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
				Protected: []string{"/home/u"},
				Started:   func(Result) { f.logf("started") },
				Finished:  func(Result) { f.logf("finished") },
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

func TestRunRefuses(t *testing.T) {
	home := []string{"/home/u"}
	run := func(dir string, protected []string, native bool, opts Options) (*fakes, []Result) {
		f := &fakes{
			sizes:     map[string]int64{path.Clean(dir): 100, "/home/u": 100},
			links:     map[string]string{"/link": "/home/u"},
			installed: []string{"uv"},
		}
		target := Target{Name: "t", Dir: dir, MaxBytes: 10}
		if native {
			target.PruneCmd, target.IsDirOnly = []string{"uv", "cache", "prune"}, true
		}
		return f, Runner{
			Caches: f, Commands: f, Index: f,
			Protected: protected,
			Started:   func(Result) { f.logf("started") },
			Finished:  func(Result) { f.logf("finished") },
		}.Run([]Target{target}, opts)
	}

	for _, tc := range []struct {
		dir       string
		protected []string
		err       string
	}{
		{"cache", home, `refused: "cache" is not an absolute path`},
		{"", home, `refused: "" is not an absolute path`},
		{"/c/link/../", home, `refused: "/c/link/../" contains ".."`},
		{"/..", home, `refused: "/.." contains ".."`},
		{"/c/../x", home, `refused: "/c/../x" contains ".."`},
		{"/", home, `refused: "/" is the root directory`},
		{"/home/u", home, `refused: "/home/u" is or contains the home directory /home/u`},
		{"/home/./u/", home, `refused: "/home/./u/" is or contains the home directory /home/u`},
		{"/home", home, `refused: "/home" is or contains the home directory /home/u`},
		{"/link", home, `refused: "/link" is or contains the home directory /home/u`},
		{"/locked", home, `refused: broken`},
		{"/c", []string{"/locked"}, `refused: broken`},
		{"/c", nil, `refused: the home directory is unknown`},
		{"/c", []string{"home", "/home/u"}, `refused: $HOME is not an absolute path`},
	} {
		for _, native := range []bool{false, true} {
			for _, dry := range []bool{false, true} {
				f, results := run(tc.dir, tc.protected, native, Options{DryRun: dry})
				if len(results) != 1 || results[0].Err == nil || results[0].Err.Error() != tc.err {
					t.Errorf("%q, native=%v, dry=%v: got %+v, want the error %s", tc.dir, native, dry, results, tc.err)
				}
				if !slices.Equal(f.log, []string{"finished"}) {
					t.Errorf("%q, native=%v, dry=%v: did %q, want only finished", tc.dir, native, dry, f.log)
				}
			}
		}
	}

	for _, dir := range []string{"/home/u/.cache", "/var/cache/x", "/var/cache/..x"} {
		if f, results := run(dir, home, false, Options{}); len(results) != 1 || results[0].Err != nil || !strings.HasPrefix(f.log[0], "evict "+dir) {
			t.Errorf("%q: got %+v and did %q, want it to run", dir, results, f.log)
		}
	}
}

// The walk must get the very path that was checked, and the index the one from the configuration, as status does.
func TestRunHandsOnTheCheckedPath(t *testing.T) {
	const dir = "/var//cache/./link/"
	for name, tc := range map[string]struct {
		target Target
		log    []string
	}{
		"files": {
			target: Target{Dir: dir},
			log:    []string{"evict /disk/x age=0s min=0s bytes=0 dry=false", "record " + dir + " 5"},
		},
		"native": {
			target: Target{Dir: dir, MaxBytes: 10, PruneCmd: []string{"go", "clean", "-modcache"}, IsDirOnly: true},
			log:    []string{"run go clean -modcache", "forget " + dir},
		},
	} {
		f := &fakes{
			sizes:     map[string]int64{"/disk/x": 100},
			links:     map[string]string{"/var/cache/link": "/disk/x"},
			installed: []string{"go"},
		}
		results := Runner{
			Caches: f, Commands: f, Index: f, Protected: []string{"/home/u"},
			Started: func(Result) {}, Finished: func(Result) {},
		}.Run([]Target{tc.target}, Options{})
		if !slices.Equal(f.log, tc.log) {
			t.Errorf("%s: did %q, want %q", name, f.log, tc.log)
		}
		if checked := slices.Compact(f.checked); !slices.Equal(checked, []string{"/disk/x"}) {
			t.Errorf("%s: checked %q, want only /disk/x", name, checked)
		}
		if len(results) != 1 || results[0].Target.Dir != dir {
			t.Errorf("%s: got %+v, want one result for %s", name, results, dir)
		}
	}
}

func TestRunSkipsADirectoryThatVanishes(t *testing.T) {
	for name, target := range map[string]Target{
		"files":  {Dir: "/c", MaxBytes: 10},
		"native": {Dir: "/c", MaxBytes: 10, PruneCmd: []string{"uv", "cache", "prune"}, IsDirOnly: true},
	} {
		f := &fakes{vanishes: "/c", installed: []string{"uv"}}
		results := Runner{
			Caches: f, Commands: f, Index: f, Protected: []string{"/home/u"},
			Started: func(Result) { f.logf("started") }, Finished: func(Result) { f.logf("finished") },
		}.Run([]Target{target}, Options{})
		f.log = slices.DeleteFunc(f.log, func(line string) bool { return strings.HasPrefix(line, "evict ") })
		if len(results) != 0 || len(f.log) != 0 {
			t.Errorf("%s: got %+v and did %q, want nothing", name, results, f.log)
		}
	}
}

func TestRunReportsANativeCacheThatItCannotMeasure(t *testing.T) {
	native := Target{Dir: "/c", MaxBytes: 10, PruneCmd: []string{"uv", "cache", "prune"}, IsDirOnly: true}
	for _, opts := range []Options{{}, {DryRun: true}, {Fix: true}} {
		f := &fakes{sizes: map[string]int64{"/c": 11}, unscannable: "/c", installed: []string{"uv"}}
		results := Runner{
			Caches: f, Commands: f, Index: f, Protected: []string{"/home/u"},
			Started: func(Result) { f.logf("started") }, Finished: func(Result) {},
		}.Run([]Target{native}, opts)
		if len(results) != 1 || !errors.Is(results[0].Err, errBroken) || slices.Contains(f.log, "started") {
			t.Errorf("%+v: got %+v and did %q, want only the error", opts, results, f.log)
		}
	}
}

func TestRunGoesOnAfterAFailure(t *testing.T) {
	f := &fakes{sizes: map[string]int64{"/ok": 1, "/bad": 1}, broken: "/bad"}
	results := Runner{
		Caches: f, Commands: f, Index: f, Protected: []string{"/home/u"},
		Started: func(Result) {}, Finished: func(Result) {},
	}.
		Run([]Target{{Name: "bad", Dir: "/bad"}, {Name: "ok", Dir: "/ok"}}, Options{})
	if len(results) != 2 || results[0].Err == nil || results[1].Err != nil {
		t.Errorf("got %+v, want a failure and then a success", results)
	}
}

func TestRunReportsABrokenLinkOfANativeTarget(t *testing.T) {
	native := Target{Dir: "/c", PruneCmd: []string{"uv", "cache", "prune"}, IsDirOnly: true}
	for name, tc := range map[string]struct {
		target Target
		err    error
	}{"native": {native, errBroken}, "files": {Target{Dir: "/c", MaxBytes: 10}, nil}} {
		f := &fakes{dangling: "/c", installed: []string{"uv"}}
		runner := Runner{
			Caches: f, Commands: f, Index: f, Protected: []string{"/home/u"},
			Started: func(Result) { f.logf("started") }, Finished: func(Result) {},
		}
		results := runner.Run([]Target{tc.target}, Options{})
		if len(f.log) != 0 || (tc.err == nil) != (len(results) == 0) || (len(results) == 1 && !errors.Is(results[0].Err, tc.err)) {
			t.Errorf("%s: got %+v and did %q, want the error %v", name, results, f.log, tc.err)
		}
		if err := runner.Check(tc.target); !errors.Is(err, tc.err) {
			t.Errorf("%s: Check gives %v, want %v", name, err, tc.err)
		}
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
		"files, over":            {[]Target{files("/over")}, []string{"forget /over", evicts, "record /over 5"}, []bool{false}},
		"files, at the limit":    {[]Target{files("/at")}, []string{"forget /at"}, nil},
		"files, broken":          {[]Target{files("/broken")}, []string{"forget /broken"}, nil},
		"files, refused":         {[]Target{files("/home")}, []string{"forget /home"}, []bool{true}},
		"files, refused, under":  {[]Target{files("/home/u")}, []string{"forget /home/u"}, nil},
		"native, over":           {[]Target{native("/over")}, []string{"forget /over", starts, "forget /over"}, []bool{false}},
		"native, at the limit":   {[]Target{native("/at")}, []string{"forget /at"}, nil},
		"native, no limit":       {[]Target{unlimited}, []string{"forget /over"}, nil},
		"native, missing":        {[]Target{native("/missing")}, []string{"forget /missing"}, nil},
		"native, broken":         {[]Target{native("/broken")}, []string{"forget /broken"}, []bool{true}},
		"native, refused, under": {[]Target{native("/home/u")}, []string{"forget /home/u"}, []bool{true}},
		"native, no binary":      {[]Target{missingBinary}, []string{"forget /over", "run absent", "forget /over"}, []bool{true}},
		"shared":                 {[]Target{native("/over"), native("/over2")}, []string{"forget /over", starts, "forget /over", "forget /over2"}, []bool{false}},
		"shared, refused first":  {[]Target{native("/home"), native("/over")}, []string{"forget /home", "forget /over", starts, "forget /over"}, []bool{true, false}},
		"shared, refused last":   {[]Target{native("/over"), native("/home")}, []string{"forget /over", starts, "forget /over", "forget /home"}, []bool{false, true}},
		"shared, under first":    {[]Target{native("/at"), native("/over")}, []string{"forget /at", "forget /over", starts, "forget /over"}, []bool{false}},
	} {
		t.Run(name, func(t *testing.T) {
			f := &fakes{
				sizes:     map[string]int64{"/over": 11, "/over2": 11, "/at": 10, "/broken": 11, "/home": 11, "/home/u": 1},
				broken:    "/broken",
				installed: []string{"uv"},
				fails:     "absent",
			}
			results := Runner{
				Caches: f, Commands: f, Index: f, Protected: []string{"/home/u"},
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
