//go:build !windows

package ingest

import (
	"errors"
	"golang.org/x/sys/unix"
)

func diskFull(err error) bool { return errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EDQUOT) }

func freeBytes(path string) (uint64, error) {
	var st unix.Statfs_t
	err := unix.Statfs(path, &st)
	return uint64(st.Bavail) * uint64(st.Bsize), err
}
