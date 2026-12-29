package eviction

import "testing"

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
