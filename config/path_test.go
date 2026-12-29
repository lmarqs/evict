package config

import "testing"

func TestExpandTilde(t *testing.T) {
	t.Setenv("HOME", "/home/u")
	for path, want := range map[string]string{
		"~": "/home/u", "~/": "/home/u/", "~/a/../b": "/home/u/a/../b", "~a": "~a", "a/~": "a/~", "/~": "/~",
	} {
		if got, err := expandPath(path); err != nil || got != want {
			t.Errorf("%s: got %q, %v, want %q", path, got, err, want)
		}
	}
	t.Setenv("HOME", "")
	for _, path := range []string{"~", "~/a"} {
		if got, err := expandPath(path); err == nil || err.Error() != "~ is unknown, because $HOME is not set" {
			t.Errorf("%s without $HOME: got %q, %v, want an error", path, got, err)
		}
	}
	if got, err := expandPath("~a"); err != nil || got != "~a" {
		t.Errorf("~a without $HOME: got %q, %v", got, err)
	}
}

// Without "$$", a file could not name a directory such as "$HOME" itself.
func TestExpandEscapedDollar(t *testing.T) {
	t.Setenv("EVICT_SET", "/set")
	for path, want := range map[string]string{
		"/a/$$EVICT_SET":   "/a/$EVICT_SET",
		"/a/$${EVICT_SET}": "/a/${EVICT_SET}",
		"/a/$${":           "/a/${",
		"/a/$${}":          "/a/${}",
		"/a/$$$$":          "/a/$$",
		"$EVICT_SET/$$/b":  "/set/$/b",
		"/a/$$$EVICT_SET":  "/a/$/set",
	} {
		if got, err := expandPath(path); err != nil || got != want {
			t.Errorf("%s: got %q, %v, want %q", path, got, err, want)
		}
	}
	for _, path := range []string{"/a/$$${", "/a/$$${}", "/a/$$$EVICT_UNSET"} {
		if got, err := expandPath(path); err == nil {
			t.Errorf("%s: got %q, want an error", path, got)
		}
	}
}
