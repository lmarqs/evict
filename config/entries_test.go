package config

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// writeConfigDir makes the default configuration directory hold files, by name, and returns its path.
func writeConfigDir(t *testing.T, files map[string]string) string {
	t.Helper()
	setCacheHome(t, t.TempDir())
	dir := filepath.Dir(DefaultPath())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func target(name, path string) string {
	return "[[target]]\nname = \"" + name + "\"\npath = \"" + path + "\"\n"
}

func names(res Resolved) (targets, checks []string) {
	for _, t := range res.Targets {
		targets = append(targets, t.Name)
	}
	for _, c := range res.Checks {
		checks = append(checks, c.Name)
	}
	return targets, checks
}

func TestLoadWithoutAFile(t *testing.T) {
	for name, files := range map[string]map[string]string{"empty directory": {}, "no .toml file": {"config.example": "x"}} {
		writeConfigDir(t, files)
		if _, err := Load(""); err == nil || !strings.Contains(err.Error(), DefaultPath()) || !strings.Contains(err.Error(), "evict init") {
			t.Errorf("%s: error %v, want one that names %s and evict init", name, err, DefaultPath())
		}
	}
	setCacheHome(t, t.TempDir())
	if _, err := Load(""); err == nil || !strings.Contains(err.Error(), DefaultPath()) {
		t.Errorf("no directory: error %v, want one that names %s", err, DefaultPath())
	}
	setCacheHome(t, "")
	if _, err := Load(""); err == nil || !strings.Contains(err.Error(), "--config") {
		t.Errorf("no home: error %v, want one that names --config", err)
	}
}

func TestLoadAddsUpTheFiles(t *testing.T) {
	writeConfigDir(t, map[string]string{
		"10-first.toml": target("first", "/first") + "[[check]]\nname = \"env\"\ntype = \"env\"\nvar = \"X\"\n",
		"20-last.toml":  "size = \"allocated\"\n" + target("last", "/last"),
		"config.toml":   "size = \"apparent\"\n" + target("main", "/main"),
	})
	res, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	targets, checks := names(res)
	if !slices.Equal(targets, []string{"main", "first", "last"}) || !slices.Equal(checks, []string{"env"}) || !res.Allocated {
		t.Errorf("got targets %q, checks %q, allocated=%v", targets, checks, res.Allocated)
	}
}

func TestLoadAddsNothing(t *testing.T) {
	writeConfigDir(t, map[string]string{"config.toml": ""})
	if res, err := Load(""); err != nil || len(res.Targets)+len(res.Checks) != 0 {
		t.Errorf("got %+v, %v, want nothing", res, err)
	}
}

func TestParseRefusesTheModeKey(t *testing.T) {
	for _, mode := range []string{"merge", "replace"} {
		_, err := Parse([]byte("mode = \""+mode+"\"\n"), "test.toml")
		if err == nil || !strings.Contains(err.Error(), "unknown config key(s): [mode]") || !strings.Contains(err.Error(), "evict init") {
			t.Errorf("%s: error %v, want an unknown key and what to do", mode, err)
		}
	}
}

func TestParseRefusesAnIncompleteEntry(t *testing.T) {
	for config, want := range map[string]string{
		"[[target]]\nname = \"go-build\"\nmax_size = \"5GiB\"\n": `target "go-build" missing required field "path"`,
		"[[target]]\npath = \"/a\"\n":                            `target missing required field "name"`,
		"[[check]]\nname = \"docker\"\nenabled = false\n":        `check "docker" missing required field "type"`,
		"[[check]]\ntype = \"docker\"\n":                         `check missing required field "name"`,
		"[[check]]\nname = \"x\"\ntype = \"other\"\n":            `check "x" has unsupported type "other"`,
	} {
		if _, err := Parse([]byte(config), "test.toml"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %v, want %s", config, err, want)
		}
	}
}

func TestLoadKeepsEachEntryInOrder(t *testing.T) {
	check := "[[check]]\nname = \"c\"\ntype = \"docker\"\n"
	writeConfigDir(t, map[string]string{
		"config.toml": target("x", "/a") + target("x", "/a/b") + target("y", "/a") + check + check,
		"more.toml":   target("x", "/a") + target("z", "/") + check,
	})
	res, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for _, target := range res.Targets {
		dirs = append(dirs, target.Name+" "+target.Dir)
	}
	if want := []string{"x /a", "x /a/b", "y /a", "x /a", "z /"}; !slices.Equal(dirs, want) {
		t.Errorf("got targets %q, want %q", dirs, want)
	}
	if _, checks := names(res); !slices.Equal(checks, []string{"c", "c", "c"}) {
		t.Errorf("got checks %q, want each of the three", checks)
	}
}

func TestParseIgnoresAbsentEntries(t *testing.T) {
	otherOS := map[string]string{"linux": "darwin", "darwin": "linux"}[runtime.GOOS]
	res, err := Parse([]byte(
		target("x", "/a")+
			target("x", "/b")+"os = \""+otherOS+"\"\n"+
			target("x", "$EVICT_UNSET")+"disabled = true\n"+
			"[[target]]\nname = \"x\"\ndisabled = true\n"+
			"[[check]]\nname = \"x\"\ntype = \"env\"\nenabled = false\n"+
			"[[check]]\nname = \"x\"\ntype = \"docker\"\nos = \""+otherOS+"\"\n"), "test.toml")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Targets) != 1 || res.Targets[0].Dir != "/a" {
		t.Errorf("got targets %+v, want only the first", res.Targets)
	}
	if len(res.Checks) != 1 || *res.Checks[0].Enabled {
		t.Errorf("got checks %+v, want only the first, turned off", res.Checks)
	}
}

func TestExamplesLoadBesideTheFileOfInit(t *testing.T) {
	examples, err := filepath.Glob("../examples/*.toml")
	if err != nil || len(examples) == 0 {
		t.Fatalf("got %q, %v", examples, err)
	}
	for _, example := range examples {
		data, err := os.ReadFile(example)
		if err != nil {
			t.Fatal(err)
		}
		dir := writeConfigDir(t, map[string]string{filepath.Base(example): string(data)})
		written, err := DefaultTOML()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(written), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(""); err != nil {
			t.Errorf("%s: %v", example, err)
		}
	}
}
