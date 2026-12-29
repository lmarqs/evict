package config

import (
	"maps"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

func TestParsePruneEnv(t *testing.T) {
	t.Setenv("HOME", "/home/u")
	want := map[string]string{"A": "$HOME/~", "B_C": ""} // values are literal
	for _, config := range []string{
		target("x", "/a") + "prune_cmd = [\"tidy\"]\nprune_env = { A = \"$HOME/~\", B_C = \"\" }\n",
		target("x", "/a") + "prune_cmd = [\"tidy\"]\n[target.prune_env]\nA = \"$HOME/~\"\nB_C = \"\"\n",
	} {
		res, err := Parse([]byte(config), "test.toml")
		if err != nil {
			t.Errorf("%s: %v", config, err)
		} else if got := res.Targets[0].PruneEnv; !maps.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", config, got, want)
		}
	}
}

func TestParseRefusesPruneEnv(t *testing.T) {
	for entry, want := range map[string]string{
		"prune_env = { A = \"b\" }\n":                               `target "x" has prune_env without prune_cmd`,
		"prune_env = {}\n":                                          `target "x" has prune_env without prune_cmd`,
		"prune_cmd = []\nprune_env = { A = \"b\" }\n":               `target "x" has prune_env without prune_cmd`,
		"prune_cmd = [\"tidy\"]\nprune_env = { \"\" = \"b\" }\n":    `target "x" prune_env: "" is not the name of a variable`,
		"prune_cmd = [\"tidy\"]\nprune_env = { \"A=B\" = \"b\" }\n": `target "x" prune_env: "A=B" is not the name of a variable`,
	} {
		if _, err := Parse([]byte(target("x", "/a")+entry), "test.toml"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %v, want %s", entry, err, want)
		}
	}
}

func TestEnvIsWrittenOnOneLine(t *testing.T) {
	env := Env{"B": "/a \"b\" $HOME \\ c", "A": "line\nbreak", "é": ", }"}
	var out strings.Builder
	if err := toml.NewEncoder(&out).Encode(File{Targets: []TargetConfig{{Name: "x", PruneEnv: env, Note: "n"}}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "prune_env = { A = ") {
		t.Errorf("no inline table in %s", &out)
	}
	var got File
	if _, err := toml.Decode(out.String(), &got); err != nil {
		t.Fatalf("%v in %s", err, &out)
	}
	if !maps.Equal(got.Targets[0].PruneEnv, env) || got.Targets[0].Note != "n" {
		t.Errorf("got %+v, want %q", got.Targets[0], env)
	}
}
