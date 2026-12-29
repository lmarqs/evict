package config

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alexrios/evict/paths"
)

func TestParseReadsEachField(t *testing.T) {
	res, err := Parse([]byte(`
[[target]]
name = "native"
category = "ml"
path = "/a"
max_age = "14d"
min_age = "1h"
max_size = "2GiB"
prune_cmd = ["tidy", "--all"]
note = "a note"
[[target]]
name = "files"
path = "/b"
prune_cmd = []
[[check]]
name = "daemon"
type = "command"
cmd = ["docker", "info"]
expect_exit = 2
message = "m"
suggestion = "s"
[[check]]
name = "limit"
type = "env"
var = "LIMIT"
enabled = false
`), "test.toml")
	if err != nil {
		t.Fatal(err)
	}
	native := paths.Target{
		Name: "native", Category: "ml", Dir: "/a", MaxAge: 14 * 24 * time.Hour, MinAge: time.Hour, MaxBytes: 2 * paths.GiB,
		PruneCmd: []string{"tidy", "--all"}, Note: "a note", IsDirOnly: true,
	}
	if len(res.Targets) != 2 || !reflect.DeepEqual(res.Targets[0], native) {
		t.Errorf("got targets %+v, want %+v first", res.Targets, native)
	} else if files := res.Targets[1]; files.IsDirOnly || len(files.PruneCmd) != 0 {
		t.Errorf("got %+v, want no native command", files)
	}
	checks := []CheckConfig{
		{Name: "daemon", Type: "command", Enabled: new(true), Cmd: []string{"docker", "info"}, ExpectExit: new(2), Message: "m", Suggestion: "s"},
		{Name: "limit", Type: "env", Enabled: new(false), Var: "LIMIT"},
	}
	if !reflect.DeepEqual(res.Checks, checks) {
		t.Errorf("got checks %+v, want %+v", res.Checks, checks)
	}
}

// A program that imports config may start from entries that no file lists.
func TestParseIntoAddsToAnyBase(t *testing.T) {
	base := Resolved{Targets: []paths.Target{{Name: "x", Dir: "/a"}}, Checks: []CheckConfig{{Name: "c", Type: "docker"}}}
	res, err := ParseInto(base, []byte(target("y", "/b")), "test.toml")
	if targets, checks := names(res); err != nil || !slices.Equal(targets, []string{"x", "y"}) || !slices.Equal(checks, []string{"c"}) {
		t.Errorf("got targets %q, checks %q, %v", targets, checks, err)
	}
	if len(base.Targets) != 1 {
		t.Errorf("base changed to %+v", base)
	}
	for config, want := range map[string]string{
		target("x", "/b"):   `target "x"`,
		target("y", "/a/b"): `overlaps target "x" (/a)`,
	} {
		if _, err := ParseInto(base, []byte(config), "test.toml"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %v, want %s", config, err, want)
		}
	}
}
