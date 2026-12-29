package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alexrios/evict/config"
)

func TestPruneEnvReachesTheCommand(t *testing.T) {
	f := newRunFixture(t)
	record := filepath.Join(f.dir, "record")
	writeFile(t, filepath.Join(f.dir, "bin", "vars"), "#!/bin/sh\necho \"$OWN,$SET,$MORE\" >> "+record+"\n", 0o755)
	t.Setenv("OWN", "own")
	t.Setenv("SET", "own")
	path := filepath.Join(f.dir, "vars.toml")
	writeFile(t, path, fmt.Sprintf(`[[target]]
name = "vars"
path = %q
max_size = "1B"
prune_cmd = ["vars"]
prune_env = { SET = "$HOME ~", MORE = "more" }
`, filepath.Join(f.dir, "tidy")), 0o644)

	// What is printed can be typed: it names the variables and quotes them for a shell.
	line := "env MORE=more 'SET=$HOME ~' vars"
	for _, tc := range []struct {
		name  string
		run   func() int
		code  int
		wants string
	}{
		{"doctor", func() int { return cmdDoctor([]string{"--config", path}) }, 1, "-> run: " + line + "\n"},
		{"run --dry-run", func() int { return cmdRun([]string{"--dry-run", "--config", path}) }, 0, "would run: " + line + "\n"},
		{"run", func() int { return cmdRun([]string{"--config", path}) }, 0, "[RUN]  vars       " + line + "\n"},
		{"doctor --fix", func() int { return cmdDoctor([]string{"--fix", "--config", path}) }, 0, "cache:vars     " + line + "\n"},
	} {
		if code, out := combinedOutput(t, tc.run); code != tc.code || !strings.Contains(out, tc.wants) {
			t.Errorf("%s: exit %d, want %d and %q: %s", tc.name, code, tc.code, tc.wants, out)
		}
	}
	if got, want := readFile(t, record), "own,$HOME ~,more\n"; got != want+want {
		t.Errorf("the command saw %q, want %q from run and from doctor --fix", got, want)
	}
}

func TestCommandsRefusePruneEnvWithoutACommand(t *testing.T) {
	for name, command := range needConfig {
		newHome(t)
		writeFile(t, config.DefaultPath(), "[[target]]\nname = \"one\"\npath = \"/a\"\nprune_env = { A = \"b\" }\n", 0o644)
		code, out := combinedOutput(t, func() int { return command() })
		if code != 1 || !strings.Contains(out, `target "one" has prune_env without prune_cmd`) {
			t.Errorf("%s: exit %d, want 1 and an error: %s", name, code, out)
		}
	}
}
