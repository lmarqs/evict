package config

import (
	"strings"
	"testing"
	"time"

	"github.com/alexrios/evict/paths"
)

func TestParseDurationAndBytes(t *testing.T) {
	d, err := ParseDuration("30d")
	if err != nil || d != 30*24*time.Hour {
		t.Fatalf("ParseDuration(30d) = %v, %v", d, err)
	}
	d, err = ParseDuration("12h")
	if err != nil || d != 12*time.Hour {
		t.Fatalf("ParseDuration(12h) = %v, %v", d, err)
	}

	b, err := ParseBytes("10GiB")
	if err != nil || b != 10*(1<<30) {
		t.Fatalf("ParseBytes(10GiB) = %d, %v", b, err)
	}
	b, err = ParseBytes("500M")
	if err != nil || b != 500*(1<<20) {
		t.Fatalf("ParseBytes(500M) = %d, %v", b, err)
	}
}

func TestParsePathAndMaxSize(t *testing.T) {
	t.Setenv("EVICT_SET", "/set")
	t.Setenv("EVICT_EMPTY", "")
	t.Setenv("HOME", "/home/u")
	parse := func(line string) (paths.Target, error) {
		config := "[[target]]\nname = \"t\"\n" + line + "\n"
		if !strings.HasPrefix(line, "path") {
			config += "path = \"/t\"\n"
		}
		res, err := Parse([]byte(config), "test.toml")
		if err != nil {
			return paths.Target{}, err
		}
		return res.Targets[0], nil
	}

	for _, tc := range []struct{ line, err string }{
		{`path = "$EVICT_UNSET/x"`, `target "t" path: $EVICT_UNSET is not set`},
		{`path = "${EVICT_EMPTY}/x"`, `target "t" path: $EVICT_EMPTY is not set`},
		{`path = "${}/x"`, `target "t" path: malformed variable in "${}/x"`},
		{`path = "/a${}/x"`, `target "t" path: malformed variable in "/a${}/x"`},
		{`path = "/a/${"`, `target "t" path: malformed variable in "/a/${"`},
		{`path = "/${EVICT_SET/x"`, `target "t" path: malformed variable in "/${EVICT_SET/x"`},
		{`path = "$EVICT_SET/${EVICT_SET}/${x"`, `target "t" path: malformed variable in "$EVICT_SET/${EVICT_SET}/${x"`},
		{`max_size = "GiB"`, `target "t" max_size: invalid byte size "GiB"`},
		{`max_size = "-1"`, `target "t" max_size: invalid byte size "-1"`},
	} {
		if _, err := parse(tc.line); err == nil || !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%s: error %v, want %s", tc.line, err, tc.err)
		}
	}

	for _, tc := range []struct {
		line, dir string
		bytes     int64
	}{
		{`path = "$EVICT_SET/x"`, "/set/x", 0},
		{`path = "/a${EVICT_SET}/x"`, "/a/set/x", 0},
		{`path = "/a/$/b"`, "/a/$/b", 0}, // a directory may have this name
		{`path = "/a/b$"`, "/a/b$", 0},
		{`path = "~"`, "/home/u", 0},
		{`path = "~/x"`, "/home/u/x", 0},
		{`path = "~//x"`, "/home/u//x", 0},
		{`path = "~/link/../docs"`, "/home/u/link/../docs", 0},
		{`max_size = "0"`, "/t", 0},
		{`max_size = "60B"`, "/t", 60},
		{`max_size = "60"`, "/t", 60},
		{`max_size = " 1.5 "`, "/t", 1},
	} {
		if got, err := parse(tc.line); err != nil || got.Dir != tc.dir || got.MaxBytes != tc.bytes {
			t.Errorf("%s: got %+v, %v, want path %s and %d bytes", tc.line, got, err, tc.dir, tc.bytes)
		}
	}
}

func TestParseMinAge(t *testing.T) {
	for line, want := range map[string]time.Duration{
		"":                0,
		`min_age = "0"`:   0,
		`min_age = "30m"`: 30 * time.Minute,
	} {
		res, err := Parse([]byte("[[target]]\nname = \"t\"\npath = \"/t\"\n"+line), "test.toml")
		if err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		if got := res.Targets[0].MinAge; got != want {
			t.Errorf("%q: got %s, want %s", line, got, want)
		}
	}
	if _, err := Parse([]byte("[[target]]\nname = \"t\"\npath = \"/t\"\nmin_age = \"soon\""), "test.toml"); err == nil || !strings.Contains(err.Error(), `target "t" min_age: `) {
		t.Errorf("error %v, want one that names min_age", err)
	}
}

func TestParseSize(t *testing.T) {
	for config, want := range map[string]bool{
		"":                     false,
		`size = "apparent"`:    false,
		`size = "allocated"`:   true,
		`size = " Allocated "`: true,
	} {
		if res, err := Parse([]byte(config), "test.toml"); err != nil || res.Allocated != want {
			t.Errorf("%q: allocated=%v, %v, want %v", config, res.Allocated, err, want)
		}
	}
	want := `invalid size "disk" (expected "apparent" or "allocated")`
	if _, err := Parse([]byte(`size = "disk"`), "test.toml"); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("error %v, want %s", err, want)
	}

	earlier := Resolved{Allocated: true}
	for config, want := range map[string]bool{
		"":                  true,
		`size = "apparent"`: false,
	} {
		if res, err := ParseInto(earlier, []byte(config), "later.toml"); err != nil || res.Allocated != want {
			t.Errorf("%q after a file with size = \"allocated\": %v, %v, want %v", config, res.Allocated, err, want)
		}
	}
}
