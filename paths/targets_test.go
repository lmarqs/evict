package paths

import (
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

func TestDefaultTargetsAndXDGCache(t *testing.T) {
	home := t.TempDir()
	xdg := filepath.Join(home, "xdg-cache")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", xdg)
	t.Setenv("UV_CACHE_DIR", "")
	t.Setenv("ZIG_GLOBAL_CACHE_DIR", "")

	targets := DefaultTargets()
	byName := make(map[string]Target, len(targets))
	for _, tgt := range targets {
		byName[tgt.Name] = tgt
		if tgt.MinAge != 2*time.Hour {
			t.Errorf("%s.MinAge = %s, want 2h", tgt.Name, tgt.MinAge)
		}
	}

	if got := byName["uv"].Dir; got != filepath.Join(xdg, "uv") {
		t.Errorf("uv.Dir = %q, want %q", got, filepath.Join(xdg, "uv"))
	}
	if got := byName["zig"].Dir; got != filepath.Join(xdg, "zig") {
		t.Errorf("zig.Dir = %q, want %q", got, filepath.Join(xdg, "zig"))
	}
	goMod := byName["go-mod"]
	if !goMod.IsDirOnly || !slices.Equal(goMod.PruneCmd, []string{"go", "clean", "-modcache"}) {
		t.Errorf("go-mod expected IsDirOnly + go clean -modcache, got %+v", goMod)
	}
}

// A ".." after a link leads elsewhere once it is cleaned away, so the runner has to see it to refuse it.
func TestDefaultTargetsKeepDotDot(t *testing.T) {
	const dir = "/base/link/.."
	for name, tc := range map[string]struct {
		env  map[string]string
		want map[string]string
	}{
		"home": {
			env: map[string]string{"HOME": dir},
			want: map[string]string{
				"npm": dir + "/.npm", "go-mod": dir + "/go/pkg/mod", "uv": dir + "/.cache/uv", "zig": dir + "/.cache/zig",
			},
		},
		"cache": {
			env:  map[string]string{"HOME": "/home/u", "XDG_CACHE_HOME": dir},
			want: map[string]string{"uv": dir + "/uv", "zig": dir + "/zig"},
		},
		"GOPATH": {
			env:  map[string]string{"HOME": "/home/u", "GOPATH": dir},
			want: map[string]string{"go-mod": dir + "/pkg/mod"},
		},
		"trailing slash": {
			env:  map[string]string{"HOME": "/home/u/", "XDG_CACHE_HOME": "/cache/"},
			want: map[string]string{"npm": "/home/u/.npm", "uv": "/cache/uv"},
		},
		"no dot-dot": {
			env:  map[string]string{"HOME": "/home//u/.", "XDG_CACHE_HOME": "/a/./b//..c/", "GOPATH": "//go"},
			want: map[string]string{"npm": "/home/u/.npm", "uv": "/a/b/..c/uv", "go-mod": "/go/pkg/mod"},
		},
	} {
		t.Run(name, func(t *testing.T) { wantDirs(t, tc.env, tc.want) })
	}
}

func TestDefaultTargetsKeepDotDotOnLinux(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("macOS does not use the XDG directories for these")
	}
	const dir = "/base/link/.."
	wantDirs(t, map[string]string{"HOME": "/home/u", "XDG_CACHE_HOME": dir, "XDG_DATA_HOME": dir}, map[string]string{
		"go-build": dir + "/go-build", "mise": dir + "/mise", "pnpm": dir + "/pnpm/store",
	})
	wantDirs(t, map[string]string{"HOME": dir}, map[string]string{
		"go-build": dir + "/.cache/go-build", "mise": dir + "/.cache/mise", "pnpm": dir + "/.local/share/pnpm/store",
	})
}

// wantDirs checks the directories of the named default targets in an environment that sets only env.
func wantDirs(t *testing.T, env, want map[string]string) {
	t.Helper()
	for _, name := range []string{
		"HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "GOPATH", "GOCACHE", "GOMODCACHE", "UV_CACHE_DIR", "ZIG_GLOBAL_CACHE_DIR",
	} {
		t.Setenv(name, env[name])
	}
	got := map[string]string{}
	for _, target := range DefaultTargets() {
		got[target.Name] = target.Dir
	}
	for name, dir := range want {
		if got[name] != dir {
			t.Errorf("%s: got %q, want %q", name, got[name], dir)
		}
	}
}
