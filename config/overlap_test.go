package config

import (
	"fmt"
	"strings"
	"testing"
)

func parseTwo(a, b string) error {
	_, err := Parse(fmt.Appendf(nil, "mode = \"replace\"\n[[target]]\nname = \"one\"\n%s\n[[target]]\nname = \"two\"\n%s\n", a, b), "test.toml")
	return err
}

func TestParseRefusesOverlappingPaths(t *testing.T) {
	t.Setenv("HOME", "/home/u")
	for _, tc := range [][2]string{
		{`path = "/a/b"`, `path = "/a/b"`},
		{`path = "/a/b"`, `path = "/a/b/c"`},
		{`path = "/a/b/c"`, `path = "/a/b"`},
		{`path = "/a/b/"`, `path = "/a//b"`},
		{`path = "/a/x/../b"`, `path = "/a/b/c"`},
		{`path = "/a/b"`, `path = "/a/b/..c"`},
		{`path = "~/a"`, `path = "/home/u/a/b"`},
		{`path = "$HOME/a"`, `path = "~/a"`},
		{`path = "/"`, `path = "/a"`},
	} {
		if err := parseTwo(tc[0], tc[1]); err == nil || !strings.Contains(err.Error(), `"one"`) || !strings.Contains(err.Error(), `"two"`) {
			t.Errorf("%s and %s: error %v, want one that names both targets", tc[0], tc[1], err)
		}
	}
}

func TestParseAcceptsPathsThatDoNotOverlap(t *testing.T) {
	for _, tc := range [][2]string{
		{`path = "/a/b"`, `path = "/a/bc"`},
		{`path = "/a/bc"`, `path = "/a/b"`},
		{`path = "/a/b"`, "path = \"/a/b\"\ndisabled = true"},
		{"path = \"/a/b\"\nos = \"plan9\"", `path = "/a/b/c"`},
	} {
		if err := parseTwo(tc[0], tc[1]); err != nil {
			t.Errorf("%s and %s: %v", tc[0], tc[1], err)
		}
	}
}
