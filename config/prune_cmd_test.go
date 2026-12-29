package config

import (
	"strings"
	"testing"
)

func TestParseRefusesACommandThatWouldNeverRun(t *testing.T) {
	const entry = "[[target]]\nname = \"x\"\npath = \"/a\"\n"
	for lines, want := range map[string]string{
		"prune_cmd = [\"tidy\"]\n":                                               `target "x" has prune_cmd without max_size`,
		"prune_cmd = [\"tidy\"]\nmax_size = \"0\"\n":                             `target "x" has prune_cmd without max_size`,
		"prune_cmd = [\"tidy\"]\nmax_age = \"1d\"\n":                             `target "x" has prune_cmd without max_size`,
		"prune_cmd = [\"tidy\"]\nmax_size = \"1B\"\nprune_env = { A = \"b\" }\n": "prune_env",
		"prune_cmd = [\"tidy\"]\nmax_size = \"1B\"\n":                            "",
		"prune_cmd = []\n":                                                       "",
		"prune_cmd = [\"tidy\"]\ndisabled = true\n":                              "",
	} {
		_, err := Parse([]byte(entry+lines), "test.toml")
		if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got the error %v, want %q", lines, err, want)
		}
	}
}
