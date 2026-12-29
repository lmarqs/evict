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
		"/c/line\nbreak\t", "/c/a..b", "/a/../b", "off", "/home/u", "/home/u/go/pkg/mod/build",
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
		"\nprune_cmd = [\"env\", \"GOMODCACHE=/home/u/go/pkg/mod\", \"go\", \"clean\", \"-modcache\"]\nnote = \"safe to re-download\"\n",
		"\nnote = \"the command also deletes package metadata and old pnpm dlx downloads in the cache directory of pnpm\"\n",
		"It runs when the cache is over max_size, or on each run without a max_size.",
		"\n[[check]]\nname = \"docker\"\ntype = \"docker\"\nenabled = true\n",
	} {
		if !strings.Contains(written, want) {
			t.Errorf("no %q in\n%s", want, written)
		}
	}
}

func TestDefaultTOMLCannotHoldInvalidUTF8(t *testing.T) {
	setCacheHome(t, "/home/u")
	t.Setenv("UV_CACHE_DIR", "/a/\xff")
	written, err := DefaultTOML()
	if want := `target "uv" path: "/a/\xff" is not valid UTF-8`; err == nil || err.Error() != want || written != "" {
		t.Errorf("got %v and %d bytes, want %s and none", err, len(written), want)
	}
}
