package httpapi

import (
	"errors"
	"io/fs"
	"net/http"
	"path/filepath"
	"strconv"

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
	if hash != "" || r.URL.Query().Get("v") == asset.Hash[:12] {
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

// Some Windows installations lack MIME registrations for WebM and Matroska.
var mediaTypes = map[string]string{
	".jpg": "image/jpeg", ".png": "image/png", ".gif": "image/gif",
	".webp": "image/webp", ".tiff": "image/tiff", ".bmp": "image/bmp",
	".webm": "video/webm", ".mp4": "video/mp4", ".m4v": "video/mp4",
	".mkv": "video/x-matroska", ".mov": "video/quicktime",
}
