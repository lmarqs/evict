package config

import (
	"slices"
	"testing"
)

func TestParsePruneCmd(t *testing.T) {
	const entry = "[[target]]\nname = \"x\"\npath = \"/a\"\nprune_cmd = [\"tidy\", \"$HOME\"]\n"
	for limits, bytes := range map[string]int64{
		"":                     0,
		"max_size = \"0\"\n":   0,
		"max_age = \"1d\"\n":   0,
		"max_size = \"1KB\"\n": 1000,
	} {
		res, err := Parse([]byte(entry+limits), "test.toml")
		if err != nil {
			t.Errorf("%q: %v", limits, err)
			continue
		}
		if got := res.Targets[0]; !got.IsNative() || !slices.Equal(got.PruneCmd, []string{"tidy", "$HOME"}) || got.MaxBytes != bytes {
			t.Errorf("%q: got %+v, want the command as written and %d bytes", limits, got, bytes)
		}
	}
}
