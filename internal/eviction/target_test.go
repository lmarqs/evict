package eviction

import "testing"

func TestOverLimit(t *testing.T) {
	for _, tc := range []struct {
		limit, bytes int64
		over         bool
	}{{10, 9, false}, {10, 10, false}, {10, 11, true}, {0, 1 << 40, false}} {
		if over := (Target{MaxBytes: tc.limit}).OverLimit(tc.bytes); over != tc.over {
			t.Errorf("%d bytes with the limit %d: got %v, want %v", tc.bytes, tc.limit, over, tc.over)
		}
	}
}
