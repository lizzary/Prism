//go:build !windows

package platform

import (
	"errors"

	"golang.org/x/sys/unix"
)

func DiskFull(err error) bool { return errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EDQUOT) }
