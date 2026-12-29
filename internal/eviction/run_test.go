package eviction

import (
	"errors"
	"fmt"
	"slices"
	"strings"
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

func (f *fakes) Exists(dir string) bool { _, ok := f.sizes[dir]; return ok }

// Same knows one link, /link, which leads to /home/u, and one directory that cannot be read, /locked.
func (f *fakes) Same(a, b string) (bool, error) {
	if a == "/locked" || b == "/locked" {
		return false, errBroken
	}
	follow := func(dir string) string {
		if dir == "/link" {
			return "/home/u"
		}
		return dir
	}
	return follow(a) == follow(b), nil
}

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
	f.logf("run %s", strings.Join(command, " "))
	if command[0] == f.fails {
		return errBroken
	}
	return nil
}

func (f *fakes) Record(dir string, bytes int64) { f.logf("record %s %d", dir, bytes) }
func (f *fakes) Forget(dir string)              { f.logf("forget %s", dir) }

func TestRun(t *testing.T) {
	files := Target{Name: "files", Dir: "/c", MaxAge: time.Hour, MinAge: 2 * time.Hour, MaxBytes: 10}
	native := Target{Name: "native", Dir: "/c", PruneCmd: []string{"uv", "cache", "prune"}, IsDirOnly: true}
	wiping := Target{Name: "wiping", Dir: "/c", MaxBytes: 10, PruneCmd: []string{"go", "clean", "-modcache"}, IsDirOnly: true}
	uncapped := wiping
	uncapped.MaxBytes = 0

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
		"files":                {target: files, log: []string{"evict /c age=1h0m0s min=2h0m0s bytes=10 dry=false", "record /c 5", "finished"}, results: 1},
		"files, dry":           {target: files, opts: Options{DryRun: true}, log: []string{"evict /c age=1h0m0s min=2h0m0s bytes=10 dry=true", "finished"}, results: 1},
		"files, other age":     {target: files, opts: Options{MaxAge: time.Minute}, log: []string{"evict /c age=1m0s min=2h0m0s bytes=10 dry=false", "record /c 5", "finished"}, results: 1},
		"files, missing":       {target: files, size: -1, log: []string{"evict /c age=1h0m0s min=2h0m0s bytes=10 dry=false"}},
		"files, broken":        {target: files, broken: true, log: []string{"finished", "forget /c"}, results: 1, err: errBroken},
		"native":               {target: native, log: []string{"started", "run uv cache prune", "forget /c", "finished"}, results: 1},
		"native, dry":          {target: native, opts: Options{DryRun: true}, log: []string{"started"}, results: 1},
		"native, missing":      {target: native, size: -1},
		"native, no binary":    {target: native, missing: true},
		"native, fails":        {target: native, fails: true, log: []string{"started", "run uv cache prune", "finished", "forget /c"}, results: 1, err: errBroken},
		"wiping, at the cap":   {target: wiping, size: 10},
		"wiping, over the cap": {target: wiping, size: 11, log: []string{"started", "run go clean -modcache", "forget /c", "finished"}, results: 1},
		"wiping, without cap":  {target: uncapped, size: 1 << 40},
		"wiping, broken":       {target: wiping, broken: true, log: []string{"finished"}, results: 1, err: errBroken},
	} {
		t.Run(name, func(t *testing.T) {
			f := &fakes{sizes: map[string]int64{"/c": tc.size}, installed: []string{"uv", "go"}}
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
		f := &fakes{sizes: map[string]int64{dir: 100}, installed: []string{"uv"}}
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

// The walk must get the very string that was checked, and the index the one from the configuration, as status does.
func TestRunHandsOnTheCheckedPath(t *testing.T) {
	const dir = "/var//cache/./x/"
	for name, tc := range map[string]struct {
		target Target
		log    []string
	}{
		"files": {
			target: Target{Dir: dir},
			log:    []string{"evict /var/cache/x age=0s min=0s bytes=0 dry=false", "record " + dir + " 5"},
		},
		"native": {
			target: Target{Dir: dir, MaxBytes: 10, PruneCmd: []string{"go", "clean", "-modcache"}, IsDirOnly: true},
			log:    []string{"run go clean -modcache", "forget " + dir},
		},
	} {
		f := &fakes{sizes: map[string]int64{"/var/cache/x": 100}, installed: []string{"go"}}
		results := Runner{
			Caches: f, Commands: f, Index: f, Protected: []string{"/home/u"},
			Started: func(Result) {}, Finished: func(Result) {},
		}.Run([]Target{tc.target}, Options{})
		if !slices.Equal(f.log, tc.log) {
			t.Errorf("%s: did %q, want %q", name, f.log, tc.log)
		}
		if len(results) != 1 || results[0].Target.Dir != dir {
			t.Errorf("%s: got %+v, want one result for %s", name, results, dir)
		}
	}
}

func TestRunGoesOnAfterAFailure(t *testing.T) {
	f := &fakes{sizes: map[string]int64{"/ok": 1}, broken: "/bad"}
	results := Runner{
		Caches: f, Commands: f, Index: f, Protected: []string{"/home/u"},
		Started: func(Result) {}, Finished: func(Result) {},
	}.
		Run([]Target{{Name: "bad", Dir: "/bad"}, {Name: "ok", Dir: "/ok"}}, Options{})
	if len(results) != 2 || results[0].Err == nil || results[1].Err != nil {
		t.Errorf("got %+v, want a failure and then a success", results)
	}
}
