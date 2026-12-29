//go:build !linux && !darwin

package cache

import (
	"io/fs"
	"time"
)

func lastAccessTime(info fs.FileInfo) time.Time {
	return info.ModTime()
}

func getHardlinkID(_ fs.FileInfo) (fileID, bool, bool) {
	return fileID{}, false, false
}

func isTransientDirErr(_ error) bool {
	return false
}

func scanTotalsFast(dir string) (ScanResult, error) {
	return scanTotalsPortable(dir)
}

func scanTotalsManyFast(dirs []string) ([]ScanResult, []error) {
	return scanTotalsManyPortable(dirs)
}

func scanFullFast(_ string) (ScanResult, error, bool) {
	return ScanResult{}, nil, false
}

func allocatedSize(info fs.FileInfo) int64 {
	return info.Size()
}
