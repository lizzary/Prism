package stats

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

func diskSpace(path string) (name string, total, free uint64, err error) {
	name = filepath.VolumeName(path)
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return
	}
	err = windows.GetDiskFreeSpaceEx(p, &free, &total, nil)
	return
}
