package config

import (
	"math"
	"testing"
)

// Property I10: ParseDuration must reject negative, NaN, Inf, and overflowing durations.
func TestCounterexample_ParseDurationInvalidInputs(t *testing.T) {
	bad := []string{"NaNd", "Infd", "+Infd", "999999d", "-1h", "-24h"}
	for _, s := range bad {
		d, err := ParseDuration(s)
		if err == nil {
			t.Errorf("COUNTEREXAMPLE I10: ParseDuration(%q) accepted -> %v (int64=%d)", s, d, int64(d))
		}
	}
}

// Property I11: ParseBytes must reject negative, NaN, Inf, and overflowing byte sizes.
func TestCounterexample_ParseBytesInvalidInputs(t *testing.T) {
	bad := []string{"NaN", "NaNGiB", "Inf", "+InfGB", "10000000TiB", "1e30B"}
	for _, s := range bad {
		b, err := ParseBytes(s)
		if err == nil {
			t.Errorf("COUNTEREXAMPLE I11: ParseBytes(%q) accepted -> %d (isMinInt64=%v)", s, b, b == math.MinInt64)
		}
	}
}

// Property I12b: Unknown TOML keys must be rejected (strict decode).
func TestCounterexample_UnknownTOMLKeySilentlyIgnored(t *testing.T) {
	raw := []byte(`
[[target]]
name = "typo-target"
path = "/tmp/typo"
max_bytes = "1GiB"
`)
	if _, err := Parse(raw, "typo.toml"); err == nil {
		t.Errorf("expected error for unknown TOML key `max_bytes`, got nil")
	}
}
