package config

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestExampleConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	res, err := Load("../config.example")
	if err != nil {
		t.Fatal(err)
	}

	var names []string
	for _, target := range res.Targets {
		names = append(names, target.Name)
		if !strings.HasPrefix(target.Dir, home+string(filepath.Separator)) {
			t.Errorf("%s: Dir = %q, want a directory under %q", target.Name, target.Dir, home)
		}
		if target.MinAge != 2*time.Hour {
			t.Errorf("%s: MinAge = %v, want 2h", target.Name, target.MinAge)
		}
		if len(target.PruneCmd) > 0 {
			t.Errorf("%s: PruneCmd = %q, want none", target.Name, target.PruneCmd)
		}
	}
	if want := []string{"go-build", "pip", "npm-cacache"}; !slices.Equal(names, want) {
		t.Errorf("targets = %q, want %q", names, want)
	}
	if len(res.Checks) > 0 {
		t.Errorf("Checks = %+v, want none", res.Checks)
	}
	if !res.Allocated {
		t.Error("Allocated = false, want true")
	}
}
