package config

import (
	"fmt"
	"strings"

	"github.com/BurntSushi/toml"
)

// Env holds environment variables by name.
type Env map[string]string

// MarshalTOML writes an inline table. The keys that someone adds below a table of its own would become variables.
func (e Env) MarshalTOML() ([]byte, error) {
	var lines strings.Builder
	if err := toml.NewEncoder(&lines).Encode(map[string]string(e)); err != nil {
		return nil, err
	}
	pairs := strings.Split(strings.TrimSuffix(lines.String(), "\n"), "\n")
	return []byte("{ " + strings.Join(pairs, ", ") + " }"), nil
}

func (e Env) check() error {
	for name := range e {
		if name == "" || strings.ContainsAny(name, "=\x00") {
			return fmt.Errorf("%q is not the name of a variable", name)
		}
	}
	return nil
}
