package platform

import (
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"unsafe"
)

// Read the version resource without running initialization code from the DLL.
func LibraryVersion(path string) (string, error) {
	var handle windows.Handle
	size, err := windows.GetFileVersionInfoSize(path, &handle)
	if err != nil {
		return "", err
	}
	if size == 0 {
		return "", errors.New("DLL has no version resource")
	}
	buf := make([]byte, size)
	if err := windows.GetFileVersionInfo(path, 0, size, unsafe.Pointer(&buf[0])); err != nil {
		return "", err
	}
	var info *windows.VS_FIXEDFILEINFO
	var n uint32
	if err := windows.VerQueryValue(unsafe.Pointer(&buf[0]), "\\", unsafe.Pointer(&info), &n); err != nil {
		return "", err
	}
	if info == nil || uintptr(n) < unsafe.Sizeof(*info) {
		return "", errors.New("invalid DLL version resource")
	}
	return fmt.Sprintf("%d.%d.%d.%d", info.FileVersionMS>>16, info.FileVersionMS&65535, info.FileVersionLS>>16, info.FileVersionLS&65535), nil
}
