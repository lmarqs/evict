//go:build linux && !(amd64 || arm64)

package cache

import (
	"errors"
	"io/fs"
	"syscall"
	"time"
)

func lastAccessTime(info fs.FileInfo) time.Time {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		atime := time.Unix(int64(st.Atim.Sec), int64(st.Atim.Nsec))
		if atime.After(info.ModTime()) {
			return atime
		}
	}
	return info.ModTime()
}

// getHardlinkID returns the identity of a file with several links, whether it has them, and how many, 0 when unknown.
func getHardlinkID(info fs.FileInfo) (fileID, bool, uint64) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fileID{}, false, 0
	}
	if st.Nlink <= 1 {
		return fileID{}, false, uint64(st.Nlink)
	}
	return fileID{Dev: uint64(st.Dev), Ino: uint64(st.Ino)}, true, uint64(st.Nlink)
}

func isTransientDirErr(err error) bool {
	return errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP)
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
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return info.Size()
	}
	return int64(st.Blocks) * statBlockSize
}
