package media

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"prism/internal/store"
)

var ErrNeedsPreview = errors.New("preview needs generation")

// PNG display copies are only needed for TIFF originals.
func IsTIFF(name string) bool {
	ext := filepath.Ext(name)
	return strings.EqualFold(ext, ".tif") || strings.EqualFold(ext, ".tiff")
}

// Asset holds an open handle to a single content revision. It can be streamed
// after releasing the gallery lock even if its pathname is later replaced.
type Asset struct {
	File *os.File
	Hash string
}

func (s *Service) Resolve(ctx context.Context, db *store.Store, root, id, hash, quality string, generate bool) (Asset, error) {
	byHash := hash != ""
	if byHash {
		if !ValidHash(hash) || quality == "stream" {
			return Asset{}, fs.ErrNotExist
		}
		f, err := s.OpenPreview(hash, quality)
		if err == nil {
			return Asset{f, hash}, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return Asset{}, err
		}
	}
	var group, name, kind string
	err := db.Read(ctx, func(tx *sql.Tx) error {
		const columns = "SELECT group_id, stored_name, kind, content_hash FROM files WHERE "
		if byHash {
			return tx.QueryRowContext(ctx, columns+"content_hash=? LIMIT 1", hash).Scan(&group, &name, &kind, &hash)
		}
		return tx.QueryRowContext(ctx, columns+"id=?", id).Scan(&group, &name, &kind, &hash)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return Asset{}, fs.ErrNotExist
	}
	if err != nil {
		return Asset{}, err
	}
	if !ValidHash(hash) {
		return Asset{}, errors.New("invalid stored content hash")
	}
	if quality == "display" && !IsTIFF(name) {
		return Asset{}, fs.ErrNotExist
	}
	if quality == "stream" || (quality == "original" && kind == "image") {
		if quality == "stream" && kind != "video" {
			return Asset{}, fs.ErrNotExist
		}
		f, err := OpenOriginal(root, group, name)
		return Asset{f, hash}, err
	}
	f, err := s.OpenPreview(hash, quality)
	if err == nil {
		return Asset{f, hash}, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return Asset{}, err
	}
	if !generate {
		return Asset{}, ErrNeedsPreview
	}
	src, err := OpenOriginal(root, group, name)
	if err != nil {
		return Asset{}, err
	}
	defer src.Close()
	if _, err := s.GenerateMissing(ctx, src, hash); err != nil {
		return Asset{}, err
	}
	f, err = s.OpenPreview(hash, quality)
	return Asset{f, hash}, err
}
