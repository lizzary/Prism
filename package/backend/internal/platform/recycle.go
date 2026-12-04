package platform

import (
	"log/slog"
	"os"

	"github.com/Bios-Marcel/wastebasket"
)

// Recycle sends an already validated, gallery-owned file to the system
// recycle bin. Volumes without a recycle bin use permanent removal.
func Recycle(path string) error {
	if err := wastebasket.Trash(path); err != nil {
		slog.Warn("system recycle bin unavailable, removing staged media", "path", path, "error", err)
		return os.Remove(path)
	}
	return nil
}
