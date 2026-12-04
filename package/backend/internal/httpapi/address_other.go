//go:build !windows

package httpapi

func windowsAddressConflict(error) bool { return false }
