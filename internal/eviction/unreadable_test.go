package eviction

import (
	"errors"
	"os"
	"slices"
	"syscall"
	"testing"
)

func TestUnreadableError(t *testing.T) {
	for want, err := range map[string]UnreadableError{
		"cannot read /c: permission denied":                                            {Dir: "/c", Whole: true, Err: syscall.EACCES},
		"cannot read /c/a: permission denied; its size is not counted":                 {Dir: "/c/a", Err: syscall.EACCES},
		"cannot read /c/a and 12 more: permission denied; their sizes are not counted": {Dir: "/c/a", More: 12, Err: syscall.EACCES},
	} {
		if got := err.Error(); got != want {
			t.Errorf("got  %q\nwant %q", got, want)
		}
		if !errors.Is(err, os.ErrPermission) {
			t.Errorf("%q is no permission error", want)
		}
	}
}

func TestRunWithAnUnreadableSize(t *testing.T) {
	const limit = 10
	part := UnreadableError{Dir: "/c/a", Err: syscall.EACCES}
	whole := UnreadableError{Dir: "/c", Whole: true, Err: syscall.EACCES}
	files := Target{Dir: "/c", MaxBytes: limit}
	native := Target{Dir: "/c", MaxBytes: limit, PruneCmd: []string{"uv"}, IsDirOnly: true}
	unlimited, unlimitedFiles := native, files
	unlimited.MaxBytes, unlimitedFiles.MaxBytes = 0, 0
	fix := Options{Fix: true}
	evicts := "evict /c age=0s min=0s bytes=10 dry=false"

	for name, tc := range map[string]struct {
		target Target
		opts   Options
		size   int64
		err    UnreadableError
		log    []string
		errs   []error // of each result
	}{
		"native, over":                {native, Options{}, limit + 1, part, []string{"run uv", "forget /c"}, []error{nil}},
		"native, at the limit":        {native, Options{}, limit, part, nil, []error{part}},
		"native, whole":               {native, Options{}, 0, whole, nil, []error{whole}},
		"native, no limit":            {unlimited, Options{}, 1, part, []string{"run uv", "forget /c"}, []error{nil}},
		"native, no limit, whole":     {unlimited, Options{}, 0, whole, []string{"run uv", "forget /c"}, []error{nil}},
		"files":                       {files, Options{}, limit, part, []string{evicts, "forget /c"}, []error{part}},
		"fix native, over":            {native, fix, limit + 1, part, []string{"forget /c", "run uv", "forget /c"}, []error{nil}},
		"fix native, at the limit":    {native, fix, limit, part, []string{"forget /c"}, []error{part}},
		"fix native, no limit, whole": {unlimited, fix, 0, whole, []string{"forget /c"}, nil},
		"fix files, over":             {files, fix, limit + 1, part, []string{"forget /c", evicts, "forget /c"}, []error{part}},
		"fix files, at the limit":     {files, fix, limit, part, []string{"forget /c"}, []error{part}},
		"fix files, whole":            {files, fix, 0, whole, []string{"forget /c"}, []error{whole}},
		"fix files, no limit":         {unlimitedFiles, fix, 1, part, []string{"forget /c"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			f := &fakes{sizes: map[string]int64{"/c": tc.size}, unreadable: tc.err}
			results := Runner{
				Caches: f, Commands: f, Index: f,
				Started: func(Result) {}, Finished: func(Result) {},
			}.Run([]Target{tc.target}, tc.opts)
			var errs []error
			for _, r := range results {
				errs = append(errs, r.Err)
				if evicted := slices.Contains(f.log, evicts); r.Outcome.Exists != evicted {
					t.Errorf("outcome %+v, want that of the eviction: %v", r.Outcome, evicted)
				}
			}
			if !slices.Equal(f.log, tc.log) || !slices.Equal(errs, tc.errs) {
				t.Errorf("did %q with the errors %v\nwant %q with %v", f.log, errs, tc.log, tc.errs)
			}
		})
	}
}
