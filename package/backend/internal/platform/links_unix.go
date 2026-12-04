//go:build unix

package platform

import (
	"os"
	"syscall"
)

func linkCount(_ string, info os.FileInfo) (uint64, error) {
	return uint64(info.Sys().(*syscall.Stat_t).Nlink), nil
}
