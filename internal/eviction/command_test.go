package eviction

import (
	"slices"
	"testing"
)

func TestCommandNamesItsVariables(t *testing.T) {
	target := Target{PruneCmd: []string{"go", "clean", "-modcache"}, PruneEnv: map[string]string{"GOMODCACHE": "/a b", "A": "1"}}
	if got, want := target.Command(), []string{"env", "A=1", "GOMODCACHE=/a b", "go", "clean", "-modcache"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	target.PruneEnv = nil
	if got := target.Command(); !slices.Equal(got, target.PruneCmd) {
		t.Errorf("without variables: got %q, want %q", got, target.PruneCmd)
	}
}

func TestShellLineQuotesWhatAShellWouldChange(t *testing.T) {
	for want, command := range map[string][]string{
		"env GOMODCACHE=/a/b-c_1.0 go clean -modcache": {"env", "GOMODCACHE=/a/b-c_1.0", "go", "clean", "-modcache"},
		"env 'GOMODCACHE=/a b' go":                     {"env", "GOMODCACHE=/a b", "go"},
		`uv --cache-dir '/$HOME/it'\''s'`:              {"uv", "--cache-dir", "/$HOME/it's"},
		"x '' '~' 'a;b' 'é'":                           {"x", "", "~", "a;b", "é"},
	} {
		if got := ShellLine(command); got != want {
			t.Errorf("%q: got %s, want %s", command, got, want)
		}
	}
}

func TestRunSetsTheVariablesOfACommand(t *testing.T) {
	wiping := Target{
		Dir: "/c", MaxBytes: 10, PruneCmd: []string{"go", "clean", "-modcache"}, PruneEnv: map[string]string{"GOMODCACHE": "/c"}, IsDirOnly: true,
	}
	for name, tc := range map[string]struct {
		size      int64
		installed []string
		log       []string
	}{
		"over the limit":  {11, []string{"go"}, []string{"run env GOMODCACHE=/c go clean -modcache", "forget /c"}},
		"at the limit":    {10, []string{"go"}, nil},
		"not installed":   {11, []string{"env"}, nil},
		"without a limit": {0, []string{"go"}, nil},
	} {
		target := wiping
		if name == "without a limit" {
			target.MaxBytes = 0
		}
		f := &fakes{sizes: map[string]int64{"/c": tc.size}, installed: tc.installed}
		results := Runner{
			Caches: f, Commands: f, Index: f, Protected: []string{"/home/u"},
			Started: func(Result) {}, Finished: func(Result) {},
		}.Run([]Target{target}, Options{})
		if !slices.Equal(f.log, tc.log) {
			t.Errorf("%s: did %q, want %q", name, f.log, tc.log)
		}
		if len(results) == 1 && !slices.Equal(results[0].Command, target.Command()) {
			t.Errorf("%s: reports %q, want %q", name, results[0].Command, target.Command())
		}
	}
}

func TestFixTellsCommandsWithOtherVariablesApart(t *testing.T) {
	native := func(dir, value string) Target {
		return Target{Dir: dir, MaxBytes: 10, PruneCmd: []string{"tidy"}, PruneEnv: map[string]string{"CACHE": value}, IsDirOnly: true}
	}
	for name, tc := range map[string]struct {
		second Target
		starts []string
	}{
		"same variables":  {native("/two", "/a"), []string{"run env CACHE=/a tidy"}},
		"other variables": {native("/two", "/b"), []string{"run env CACHE=/a tidy", "run env CACHE=/b tidy"}},
	} {
		f := &fakes{sizes: map[string]int64{"/one": 11, "/two": 11}, installed: []string{"tidy"}}
		Runner{
			Caches: f, Commands: f, Index: f, Protected: []string{"/home/u"},
			Started: func(Result) {}, Finished: func(Result) {},
		}.Run([]Target{native("/one", "/a"), tc.second}, Options{Fix: true})
		starts := slices.DeleteFunc(f.log, func(line string) bool { return line[:3] != "run" })
		if !slices.Equal(starts, tc.starts) {
			t.Errorf("%s: did %q, want %q", name, starts, tc.starts)
		}
	}
}
