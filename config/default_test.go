package config

import (
	"reflect"
	"strings"
	"testing"

	"github.com/alexrios/evict/paths"
)

// setCacheHome makes the built-in paths depend on home alone.
func setCacheHome(t *testing.T, home string) {
	t.Helper()
	t.Setenv("HOME", home)
	for _, name := range []string{
		"XDG_CACHE_HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "GOCACHE", "GOMODCACHE", "GOPATH", "UV_CACHE_DIR", "ZIG_GLOBAL_CACHE_DIR",
	} {
		t.Setenv(name, "")
	}
}

func TestDefaultTOMLHoldsTheBuiltInTargetsAndChecks(t *testing.T) {
	setCacheHome(t, "/home/u")
	for _, dir := range []string{
		"/c/go-build", `/c/a "quoted" 'name'`, `/c/back\slash\n`, "/c/$HOME", "/c/${HOME}", "/c/${", "/c/$$", "/c/$", "/c/ é#~",
		"/c/line\nbreak\t", "/c/a..b",
	} {
		t.Setenv("GOCACHE", dir)
		t.Setenv("GOMODCACHE", "/m"+dir)
		written, err := DefaultTOML()
		if err != nil {
			t.Errorf("%q: %v", dir, err)
			continue
		}
		res, err := Parse([]byte(written), "test.toml")
		if err != nil {
			t.Errorf("%q: %v in\n%s", dir, err, written)
			continue
		}
		if want := paths.DefaultTargets(); want[0].Dir != dir || !reflect.DeepEqual(res.Targets, want) {
			t.Errorf("%q: got targets %+v, want %+v", dir, res.Targets, want)
		}
		if want := DefaultChecks(); !reflect.DeepEqual(res.Checks, want) {
			t.Errorf("%q: got checks %+v, want %+v", dir, res.Checks, want)
		}
		if res.Allocated {
			t.Errorf("%q: sizes count allocated disk space", dir)
		}
	}
}

func TestDefaultTOMLSpellsOutEachField(t *testing.T) {
	setCacheHome(t, "/home/u")
	written, err := DefaultTOML()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"\nsize = \"apparent\"\n",
		"\n[[target]]\nname = \"npm\"\npath = \"/home/u/.npm\"\nmax_age = \"30d\"\nmin_age = \"2h\"\nmax_size = \"3GiB\"\n",
		"\nprune_cmd = [\"go\", \"clean\", \"-modcache\"]\nprune_env = { GOMODCACHE = \"/home/u/go/pkg/mod\" }\nnote = \"safe to re-download\"\n",
		"\nnote = \"the command also deletes package metadata and old pnpm dlx downloads in the cache directory of pnpm\"\n",
		"\"evict run\" runs it each time, whatever the size.",
		"\"evict doctor --fix\" runs any prune_cmd only over max_size.",
		"\n[[check]]\nname = \"docker\"\ntype = \"docker\"\nenabled = true\n",
	} {
		if !strings.Contains(written, want) {
			t.Errorf("no %q in\n%s", want, written)
		}
	}
}

func TestDefaultTOMLRefusesAPath(t *testing.T) {
	for _, tc := range []struct {
		env, value string
		want       []string
	}{
		{"GOCACHE", "off", []string{`"go-build"`, `"off"`, "not absolute"}},
		{"GOCACHE", "~/cache", []string{`"go-build"`, `"~/cache"`, "not absolute"}},
		{"UV_CACHE_DIR", "/a/../b", []string{`"uv"`, `"/a/../b"`, `".."`}},
		{"UV_CACHE_DIR", "/a/\xff", []string{`"uv"`, `"/a/\xff"`, "UTF-8"}},
		{"GOCACHE", "/home/u/go/pkg/mod/build", []string{`"go-build"`, "/home/u/go/pkg/mod/build", `"go-mod"`, "overlaps"}},
		{"ZIG_GLOBAL_CACHE_DIR", "/home/u", []string{`"zig"`, "(/home/u)", "overlaps"}},
	} {
		t.Run(tc.env+"="+tc.value, func(t *testing.T) {
			setCacheHome(t, "/home/u")
			t.Setenv(tc.env, tc.value)
			written, err := DefaultTOML()
			if err == nil || written != "" {
				t.Fatalf("got %v and %d bytes, want an error and none", err, len(written))
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q, want %s in it", err, want)
				}
			}
		})
	}
}
