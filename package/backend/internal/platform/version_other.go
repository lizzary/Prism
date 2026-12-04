//go:build !windows

package platform

import "errors"

func LibraryVersion(path string) (string, error) {
	return "", errors.New("library ABI check requires the inference driver")
}
