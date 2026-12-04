package platform

import (
	"errors"
	"fmt"
	"os"
)

// CheckPrivateFile rejects links and special files before opening mutable
// gallery metadata. A hard-linked database would have two directory locks and
// two WAL paths for the same underlying file. An absent file can be created.
func CheckPrivateFile(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("expected a regular file at %s", path)
	}
	n, err := linkCount(path, info)
	if err != nil {
		return fmt.Errorf("inspect file links for %s: %w", path, err)
	}
	if n != 1 {
		return fmt.Errorf("cannot use hard-linked gallery file %s", path)
	}
	return nil
}
