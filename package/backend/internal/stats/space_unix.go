//go:build !windows

package stats

import (
	"path/filepath"

	"golang.org/x/sys/unix"
)

func diskSpace(path string) (string, uint64, uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return "", 0, 0, err
	}
	// Display the mount point of the device containing the gallery.
	var location unix.Stat_t
	if err := unix.Stat(path, &location); err != nil {
		return "", 0, 0, err
	}
	mount := filepath.Clean(path)
	for {
		parent := filepath.Dir(mount)
		if parent == mount {
			break
		}
		var ancestor unix.Stat_t
		if err := unix.Stat(parent, &ancestor); err != nil {
			return "", 0, 0, err
		}
		if ancestor.Dev != location.Dev {
			break
		}
		mount = parent
	}
	return mount, uint64(st.Blocks) * uint64(st.Bsize), uint64(st.Bavail) * uint64(st.Bsize), nil
}
