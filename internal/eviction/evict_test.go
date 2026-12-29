package eviction

import (
	"errors"
	"slices"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

func file(path string, size int64, age time.Duration) File {
	return File{Path: path, Size: size, LastAccess: now.Add(-age)}
}

func TestEvict(t *testing.T) {
	const day = 24 * time.Hour
	shared := func(path string, age time.Duration) File {
		f := file(path, 100, age)
		f.ID, f.HasID = FileID{Dev: 1, Ino: 7}, true
		return f
	}
	for name, tc := range map[string]struct {
		files   []File
		total   int64
		limits  Limits
		removed []string
		after   int64
	}{
		"no limits": {
			files: []File{file("a", 100, 90*day)}, total: 100,
			after: 100,
		},
		"only what is too old": {
			files: []File{file("new", 100, day), file("old", 100, 31*day)}, total: 200,
			limits:  Limits{MaxAge: 30 * day},
			removed: []string{"old"}, after: 100,
		},
		"oldest first until under the cap": {
			files: []File{file("new", 100, day), file("oldest", 100, 3*day), file("older", 100, 2*day)}, total: 300,
			limits:  Limits{MaxBytes: 200},
			removed: []string{"oldest"}, after: 200,
		},
		"a size equal to the cap stays": {
			files: []File{file("a", 100, day)}, total: 100,
			limits: Limits{MaxBytes: 100},
			after:  100,
		},
		"a hardlinked file frees its size with its last link": {
			files: []File{shared("link1", 3*day), shared("link2", 2*day), file("new", 100, day)}, total: 200,
			limits:  Limits{MaxBytes: 100},
			removed: []string{"link1", "link2"}, after: 100,
		},
		"a young file stays under both limits": {
			files: []File{file("1h", 100, time.Hour), file("3h", 100, 3*time.Hour)}, total: 200,
			limits:  Limits{MaxAge: 30 * time.Minute, MinAge: 2 * time.Hour, MaxBytes: 50},
			removed: []string{"3h"}, after: 100,
		},
		"a file of exactly the minimum age goes": {
			files: []File{file("2h", 100, 2*time.Hour)}, total: 100,
			limits:  Limits{MinAge: 2 * time.Hour, MaxBytes: 50},
			removed: []string{"2h"}, after: 0,
		},
		"a file from the future stays": {
			files: []File{file("future", 100, -time.Hour)}, total: 100,
			limits: Limits{MinAge: 2 * time.Hour, MaxBytes: 50},
			after:  100,
		},
		"a file from the future goes without a minimum age": {
			files: []File{file("future", 100, -time.Hour)}, total: 100,
			limits:  Limits{MaxBytes: 50},
			removed: []string{"future"}, after: 0,
		},
		"a cache of young files stays over its limit": {
			files: []File{file("a", 100, time.Hour), file("b", 100, time.Hour)}, total: 200,
			limits: Limits{MinAge: 2 * time.Hour, MaxBytes: 50},
			after:  200,
		},
	} {
		t.Run(name, func(t *testing.T) {
			var removed []string
			got, err := Evict(slices.Clone(tc.files), tc.total, tc.limits, now, func(f File) error {
				removed = append(removed, f.Path)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			want := Outcome{
				Exists: true, BeforeBytes: tc.total, AfterBytes: tc.after,
				ReclaimedBytes: tc.total - tc.after, RemovedFiles: len(tc.removed),
			}
			if !slices.Equal(removed, tc.removed) || got != want {
				t.Errorf("removed %v, %+v\nwant %v, %+v", removed, got, tc.removed, want)
			}

			want.DryRun = true
			if dry, err := Evict(slices.Clone(tc.files), tc.total, tc.limits, now, nil); err != nil || dry != want {
				t.Errorf("dry run: %+v, %v\nwant %+v", dry, err, want)
			}
		})
	}
}

func TestEvictCountsOnlyWhatIsFreed(t *testing.T) {
	for links, reclaimed := range map[uint64]int64{
		2: 100,
		3: 0,   // one link is elsewhere
		0: 100, // unknown
	} {
		link := func(path string) File {
			f := file(path, 100, 2*time.Hour)
			f.ID, f.HasID, f.Links = FileID{Dev: 1, Ino: 7}, true, links
			return f
		}
		got, err := Evict([]File{link("a"), link("b")}, 100, Limits{MaxAge: time.Hour}, now, func(File) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		if got.ReclaimedBytes != reclaimed || got.AfterBytes != 0 || got.RemovedFiles != 2 {
			t.Errorf("%d links: got %+v, want %d bytes reclaimed and 0 left", links, got, reclaimed)
		}
	}
}

func TestEvictKeepsWhatIsInUse(t *testing.T) {
	files := []File{file("oldest", 100, 3*time.Hour), file("older", 100, 2*time.Hour), file("new", 100, time.Hour)}
	got, err := Evict(files, 300, Limits{MaxBytes: 200}, now, func(f File) error {
		if f.Path == "oldest" {
			return ErrInUse
		}
		return nil
	})
	if err != nil {
		t.Errorf("error %v, want none", err)
	}
	if got.RemovedFiles != 1 || got.AfterBytes != 200 {
		t.Errorf("got %+v, want one file removed and 200 bytes left", got)
	}
}

func TestEvictGoesOnPastAFileItCannotRemove(t *testing.T) {
	files := []File{file("stuck", 100, 3*time.Hour), file("next", 100, 2*time.Hour), file("new", 100, time.Hour)}
	denied := errors.New("denied")
	got, err := Evict(files, 300, Limits{MaxBytes: 200}, now, func(f File) error {
		if f.Path == "stuck" {
			return denied
		}
		return nil
	})
	if !errors.Is(err, denied) {
		t.Errorf("error %v, want %v", err, denied)
	}
	if got.RemovedFiles != 1 || got.AfterBytes != 200 {
		t.Errorf("got %+v, want one file removed and 200 bytes left", got)
	}
}
