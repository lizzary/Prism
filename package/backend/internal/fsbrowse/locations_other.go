//go:build !windows

package fsbrowse

import (
	"os"
	"path/filepath"
)

func systemLocations() ([]Location, []Location, error) {
	var common []Location
	if home, err := os.UserHomeDir(); err == nil {
		for _, name := range []string{"Desktop", "Documents", "Downloads", "Pictures"} {
			common = append(common, Location{name, filepath.Join(home, name)})
		}
	}
	return []Location{{"/", "/"}}, common, nil
}
