//go:build darwin || (linux && !(amd64 || arm64))

package cache

import "testing"

func backendScanners(*testing.T) (full, totals map[string]scanner) { return nil, nil }
