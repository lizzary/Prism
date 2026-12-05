package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"prism/internal/media"
)

func (s *server) mediaRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /media/{id}/{quality}", s.serveMedia)
	mux.HandleFunc("GET /media/h/{hash}/{quality}", s.serveMedia)
}
func (s *server) serveMedia(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	quality := r.PathValue("quality")
	hash := r.PathValue("hash")
	if !media.ValidQuality(quality) && !(quality == "stream" && hash == "") {
		writeError(w, 400, "invalid", "Unknown media quality.", "quality")
		return
	}
	res := requestResources(r)
	var asset media.Asset
	var temporary string
	defer func() {
		if temporary != "" {
			_ = os.Remove(temporary)
		}
	}()
	lookup := func(generate bool) error {
		unlock, err := res.Session.Shared(ctx)
		if err != nil {
			return err
		}
		defer unlock()
		unlockFiles, err := res.Gallery.MediaReadLock(ctx)
		if err != nil {
			return err
		}
		defer unlockFiles()
		asset, err = res.Media.Resolve(ctx, res.Session.Store, res.Session.Path, r.PathValue("id"), hash, quality, generate)
		if errors.Is(err, fs.ErrNotExist) && media.ValidHash(hash) && res.Snapshots != nil {
			if !generate {
				return media.ErrNeedsPreview
			}
			asset, temporary, err = historyPreview(ctx, res, hash, quality)
		}
		return err
	}
	err := lookup(false)
	if errors.Is(err, media.ErrNeedsPreview) {
		err = s.tasks.Unit(ctx, func() error { return lookup(true) })
	}
	if errors.Is(err, fs.ErrNotExist) {
		writeError(w, 404, "notFound", "Media not found.", "")
		return
	}
	if err != nil {
		s.failure(w, err)
		return
	}
	defer asset.File.Close()
	info, err := asset.File.Stat()
	if err != nil {
		s.failure(w, err)
		return
	}
	w.Header().Add("Vary", "Cookie")
	if !s.app.PasswordEnabled() && (hash != "" || r.URL.Query().Get("v") == asset.Hash[:12]) {
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.Header().Set("ETag", strconv.Quote(asset.Hash+"-"+quality))
	if t := mediaTypes[filepath.Ext(info.Name())]; t != "" {
		w.Header().Set("Content-Type", t)
	}
	http.ServeContent(w, r, info.Name(), info.ModTime(), asset.File)
}

// Decoders, ffmpeg and range responses require a seekable original. Spool
// only on a cache miss and remove the temporary file after the last reader.
func historyPreview(ctx context.Context, res *Resources, hash, quality string) (media.Asset, string, error) {
	r, n, name, err := res.Snapshots.LookupBlob(ctx, hash)
	if errors.Is(err, sql.ErrNoRows) {
		return media.Asset{}, "", fs.ErrNotExist
	}
	if err != nil {
		return media.Asset{}, "", err
	}
	defer r.Close()
	ext := strings.ToLower(filepath.Ext(name))
	if quality == "display" && !media.IsTIFF(name) {
		return media.Asset{}, "", fs.ErrNotExist
	}
	f, err := os.CreateTemp(filepath.Join(res.Session.Path, "temp"), "snapshot-preview-*"+ext)
	if err != nil {
		return media.Asset{}, "", err
	}
	keep := false
	defer func() {
		if !keep {
			f.Close()
			_ = os.Remove(f.Name())
		}
	}()
	if _, err := io.CopyN(f, r, n); err != nil {
		return media.Asset{}, "", err
	}
	if quality == "original" && strings.HasPrefix(mediaTypes[ext], "image/") {
		actual, err := media.ContentHash(f, n)
		if err != nil {
			return media.Asset{}, "", err
		}
		if actual != hash {
			return media.Asset{}, "", media.ErrUnreadable
		}
		if _, err = f.Seek(0, io.SeekStart); err != nil {
			return media.Asset{}, "", err
		}
		keep = true
		return media.Asset{File: f, Hash: hash}, f.Name(), nil
	}
	if _, err := res.Media.GenerateMissing(ctx, f, hash); err != nil {
		return media.Asset{}, "", err
	}
	preview, err := res.Media.OpenPreview(hash, quality)
	return media.Asset{File: preview, Hash: hash}, "", err
}

// Some Windows installations lack MIME registrations for WebM and Matroska.
var mediaTypes = map[string]string{
	".jpg": "image/jpeg", ".png": "image/png", ".gif": "image/gif",
	".webp": "image/webp", ".tiff": "image/tiff", ".tif": "image/tiff", ".bmp": "image/bmp",
	".webm": "video/webm", ".mp4": "video/mp4", ".m4v": "video/mp4",
	".mkv": "video/x-matroska", ".mov": "video/quicktime",
}
