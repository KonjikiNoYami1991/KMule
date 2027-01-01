//go:build !windows

package engine

import (
	"os"
	"syscall"
)

// freeSpace returns the bytes available in dir, or -1 if unknown.
func freeSpace(dir string) int64 {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return -1
	}
	return int64(st.Bavail) * int64(st.Bsize)
}

// markSparse is for Windows: here a new file is sparse already.
func markSparse(*os.File) {}

// allocated is how many bytes of a file are on the disk, holes excluded.
func allocated(_ string, fi os.FileInfo) int64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int64(st.Blocks) * 512
	}
	return fi.Size()
}
