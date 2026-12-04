package fsbrowse

import "golang.org/x/sys/windows"

func systemLocations() ([]Location, []Location, error) {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil, nil, err
	}
	roots := []Location{}
	for i := 0; i < 26; i++ {
		if mask&(1<<i) != 0 {
			name := string(rune('A'+i)) + ":"
			roots = append(roots, Location{name, name + "\\"})
		}
	}
	var common []Location
	for _, folder := range []struct {
		name string
		id   *windows.KNOWNFOLDERID
	}{
		{"Desktop", windows.FOLDERID_Desktop}, {"Documents", windows.FOLDERID_Documents},
		{"Downloads", windows.FOLDERID_Downloads}, {"Pictures", windows.FOLDERID_Pictures},
	} {
		if path, err := windows.KnownFolderPath(folder.id, 0); err == nil {
			common = append(common, Location{folder.name, path})
		}
	}
	return roots, common, nil
}
