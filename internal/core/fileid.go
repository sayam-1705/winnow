package core

import (
	"io/fs"
	"syscall"
)

// FileID returns the device and inode of a file, or zeros if unavailable.
// Two files with the same FileID are hard links to the same data.
func FileID(fi fs.FileInfo) (dev, ino uint64) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev), uint64(st.Ino)
	}
	return 0, 0
}
