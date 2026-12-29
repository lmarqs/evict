//go:build linux && (amd64 || arm64)

package cache

import "testing"

// backendScanners returns the walk with each way to read a file's metadata: Scan silently picks one per host.
func backendScanners(t *testing.T) (full, totals map[string]scanner) {
	t.Helper()
	walk := func(collectFiles, uring bool) scanner {
		return func(dir string) (ScanResult, error) {
			res, errs := walkLinux([]string{dir}, collectFiles, uring)
			return res[0], errs[0]
		}
	}
	full = map[string]scanner{"fstatat": walk(true, false)}
	totals = map[string]scanner{"fstatat totals": walk(false, false)}

	ring, ok := newStatxRing(8, true)
	if !ok {
		t.Log("io_uring is unavailable in this environment, so only fstatat runs")
		return full, totals
	}
	ring.close()
	full["io_uring"], totals["io_uring totals"] = walk(true, true), walk(false, true)
	return full, totals
}
