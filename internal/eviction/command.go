package eviction

import (
	"maps"
	"slices"
	"strings"
)

// Command returns the native command with its variables, the way someone would type it: env NAME=value command.
func (t Target) Command() []string {
	if len(t.PruneEnv) == 0 {
		return t.PruneCmd
	}
	command := []string{"env"}
	for _, name := range slices.Sorted(maps.Keys(t.PruneEnv)) {
		command = append(command, name+"="+t.PruneEnv[name])
	}
	return append(command, t.PruneCmd...)
}

// ShellLine joins command into a line that a shell splits into the same words again.
func ShellLine(command []string) string {
	words := make([]string, len(command))
	for i, word := range command {
		words[i] = quote(word)
	}
	return strings.Join(words, " ")
}

func quote(word string) string {
	isPlain := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("@%_+=:,./-", r)
	}
	if word != "" && strings.TrimLeftFunc(word, isPlain) == "" {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}
