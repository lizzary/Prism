package media

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func cacheRel(name string) string {
	ext := filepath.Ext(name)
	hash, q, ok := strings.Cut(strings.TrimSuffix(name, ext), "-")
	if !ok || (ext != ".jpg" && ext != ".png") || !ValidHash(hash) || !ValidQuality(q) {
		return ""
	}
	return filepath.Join(hash[:2], name)
}

func (s *Service) HasPreviews(hash, kind string) bool {
	s.bytesMu.Lock()
	defer s.bytesMu.Unlock()
	for _, q := range []string{"low", "medium", "high", "original"} {
		if q == "original" && kind != "video" {
			continue
		}
		base := hash + "-" + q
		if s.sizes[base+".png"] == 0 && s.sizes[base+".jpg"] == 0 {
			return false
		}
	}
	return true
}

// Prune performs the opening sweep. A nil reference set retains the cache,
// for example when snapshot history also owns some of its contents.
func (s *Service) Prune(ctx context.Context, refs map[string]bool) error {
	defer func() { s.bytesMu.Lock(); s.protected = nil; s.bytesMu.Unlock() }()
	if refs == nil {
		return nil
	}
	s.bytesMu.Lock()
	var names []string
	for name := range s.sizes {
		if !refs[name[:64]] {
			names = append(names, name)
		}
	}
	s.bytesMu.Unlock()
	root, err := os.OpenRoot(s.previews)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		hash := name[:64]
		s.bytesMu.Lock()
		if !s.protected[hash] {
			err = root.Remove(cacheRel(name))
			if errors.Is(err, fs.ErrNotExist) {
				err = nil
			}
			if err == nil {
				s.bytes -= s.sizes[name]
				delete(s.sizes, name)
			}
		}
		s.bytesMu.Unlock()
		if err != nil {
			return err
		}
	}
	return nil
}
