//go:build windows

package httpapi

import (
	"errors"
	"golang.org/x/sys/windows"
)

// Windows can also report access denied for an exclusively bound port.
func windowsAddressConflict(err error) bool {
	return errors.Is(err, windows.WSAEADDRINUSE) || errors.Is(err, windows.WSAEACCES)
}
