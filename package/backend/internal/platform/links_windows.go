package platform

import (
	"os"

	"golang.org/x/sys/windows"
)

func linkCount(path string, _ os.FileInfo) (uint64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	var stat windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &stat); err != nil {
		return 0, err
	}
	return uint64(stat.NumberOfLinks), nil
}
