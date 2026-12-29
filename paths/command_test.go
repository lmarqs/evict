package paths

import (
	"slices"
	"testing"
)

// A tool that chose its directory itself could clean one that no configuration lists.
func TestDefaultCommandsNameTheirDirectory(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"from the home":        {"HOME": "/home/u"},
		"from XDG and GOPATH":  {"HOME": "/home/u", "XDG_CACHE_HOME": "/xdg", "XDG_DATA_HOME": "/data", "GOPATH": "/go"},
		"from their variables": {"HOME": "/home/u", "GOMODCACHE": "/mod", "UV_CACHE_DIR": "/uv"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, variable := range []string{"HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "GOPATH", "GOMODCACHE", "UV_CACHE_DIR"} {
				t.Setenv(variable, env[variable])
			}
			var native []string
			for _, target := range DefaultTargets() {
				if !target.IsNative() {
					continue
				}
				native = append(native, target.Name)
				want := map[string][]string{
					"go-mod": {"env", "GOMODCACHE=" + target.Dir, "go", "clean", "-modcache"},
					"uv":     {"uv", "cache", "prune", "--cache-dir", target.Dir},
					"pnpm":   {"pnpm", "store", "prune", "--store-dir", target.Dir},
				}[target.Name]
				if got := target.Command(); !slices.Equal(got, want) {
					t.Errorf("%s: got %q, want %q", target.Name, got, want)
				}
			}
			if want := []string{"go-mod", "uv", "pnpm"}; !slices.Equal(native, want) {
				t.Errorf("native targets are %q, want %q", native, want)
			}
		})
	}
}
