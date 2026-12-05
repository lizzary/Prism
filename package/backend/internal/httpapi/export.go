package httpapi

import (
	"context"
	"errors"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"prism/internal/exporting"
	"prism/internal/media"
	"prism/internal/settings"
)

func (s *server) exportRoutes(mux *http.ServeMux) {
	s.withSession(mux, "GET /api/export/options", s.exportOptions)
	s.withSession(mux, "GET /api/export/keys", func(w http.ResponseWriter, r *http.Request, res *Resources) {
		values, err := settings.Get(r.Context(), res.Session)
		s.result(w, r, exporting.Keys(values.Language), err)
	})
	s.withSession(mux, "POST /api/export/preview", s.exportPreview)
	s.withSession(mux, "POST /api/export", s.startExport)
	s.withSession(mux, "GET /api/export/last/{scope}", func(w http.ResponseWriter, r *http.Request, res *Resources) {
		config, err := exporting.Last(r.Context(), res.Session, r.PathValue("scope"))
		s.result(w, r, config, err)
	})
	s.withSession(mux, "PUT /api/export/last/{scope}", func(w http.ResponseWriter, r *http.Request, res *Resources) {
		cfg, ok := readObject(w, r)
		if !ok {
			return
		}
		err := exporting.SaveLast(r.Context(), res.Session, r.PathValue("scope"), cfg)
		if err == nil {
			s.bus.Publish("exports", nil)
			s.bus.Publish("snapshots", nil)
		}
		s.result(w, r, nil, err)
	})
	s.withSession(mux, "POST /api/export/name-preview", func(w http.ResponseWriter, r *http.Request, res *Resources) {
		var input struct {
			Template []settings.Segment `json:"template"`
		}
		if !decode(w, r, &input) {
			return
		}
		values, err := settings.Get(r.Context(), res.Session)
		if err != nil {
			s.failure(w, err)
			return
		}
		names, err := exporting.NamePreview(r.Context(), res.Session, input.Template, values.Language)
		s.result(w, r, names, err)
	})
	s.withSession(mux, "POST /api/downloads", s.startDownload)
	s.withSession(mux, "GET /api/files/{id}/download", s.singleDownload)
	mux.HandleFunc("GET /api/downloads/{taskId}", func(w http.ResponseWriter, r *http.Request) {
		file, name, err := requestResources(r).Jobs.OpenDownload(r.PathValue("taskId"))
		s.attachment(w, r, file, name, err)
	})
}

func (s *server) exportOptions(w http.ResponseWriter, r *http.Request, res *Resources) {
	query := r.URL.Query()
	scope := query.Get("scope")
	if scope == "" {
		scope = "home"
	}
	var groups []string
	for _, ids := range query["groups"] {
		for _, id := range strings.Split(ids, ",") {
			if id != "" {
				groups = append(groups, id)
			}
		}
	}
	values, err := settings.Get(r.Context(), res.Session)
	if err != nil {
		s.failure(w, err)
		return
	}
	options, err := exporting.Options(r.Context(), res.Session, res.Gallery, scope, groups, values.Language)
	s.result(w, r, options, err)
}

func (s *server) exportPreview(w http.ResponseWriter, r *http.Request, res *Resources) {
	var input struct {
		Config    exporting.Config `json:"config"`
		MaxPerDir int              `json:"maxPerDir"`
	}
	input.MaxPerDir = 5
	if !decode(w, r, &input) {
		return
	}
	values, err := settings.Get(r.Context(), res.Session)
	if err != nil {
		s.failure(w, err)
		return
	}
	tree, err := exporting.Preview(r.Context(), res.Session, input.Config, values.Language, input.MaxPerDir)
	s.result(w, r, tree, err)
}

type taskReceipt struct {
	TaskID string `json:"taskId"`
	Files  int    `json:"files"`
}

func (s *server) startExport(w http.ResponseWriter, r *http.Request, res *Resources) {
	var input struct {
		Config exporting.Config `json:"config"`
	}
	if !decode(w, r, &input) {
		return
	}
	cfg := input.Config
	values, err := settings.Get(r.Context(), res.Session)
	if err != nil {
		s.failure(w, err)
		return
	}
	total, err := exporting.Count(r.Context(), res.Session, cfg)
	if err != nil {
		s.failure(w, err)
		return
	}
	if total == 0 {
		writeError(w, 409, "nothing", "No files match the export selection.", "")
		return
	}
	id, err := res.Jobs.Export(cfg.OutputDir, values.Conflict, total, func(ctx context.Context) ([]exporting.Entry, error) {
		unlock, err := res.Session.Shared(ctx)
		if err != nil {
			return nil, err
		}
		defer unlock()
		return exporting.Plan(ctx, res.Session, cfg, values.Language, time.Now())
	})
	s.result(w, r, taskReceipt{id, total}, err)
}

func (s *server) startDownload(w http.ResponseWriter, r *http.Request, res *Resources) {
	var input struct {
		IDs []string `json:"ids"`
	}
	if !decode(w, r, &input) {
		return
	}
	values, err := settings.Get(r.Context(), res.Session)
	if err != nil {
		s.failure(w, err)
		return
	}
	now := time.Now()
	entries, err := exporting.DownloadPlan(r.Context(), res.Session, input.IDs, values.DownloadName, values.Language, now)
	if err != nil {
		s.failure(w, err)
		return
	}
	if len(entries) == 1 {
		link := "/api/files/" + url.PathEscape(entries[0].ID) + "/download"
		for _, segment := range values.DownloadName {
			if segment.ID == "export.time" || segment.ID == "export.date" {
				link += "?at=" + url.QueryEscape(now.Format(time.RFC3339))
				break
			}
		}
		s.result(w, r, map[string]string{"url": link, "name": entries[0].RelPath}, nil)
		return
	}
	id, err := res.Jobs.Pack(entries, now)
	s.result(w, r, taskReceipt{id, len(entries)}, err)
}

// Resolve the name and open the same revision under the media read lock.
func openSingleDownload(ctx context.Context, res *Resources, id string, now time.Time) (*os.File, string, error) {
	release, err := res.Gallery.MediaReadLock(ctx)
	if err != nil {
		return nil, "", err
	}
	defer release()
	values, err := settings.Get(ctx, res.Session)
	if err != nil {
		return nil, "", err
	}
	entries, err := exporting.DownloadPlan(ctx, res.Session, []string{id}, values.DownloadName, values.Language, now)
	if err != nil {
		return nil, "", err
	}
	e := entries[0]
	file, err := media.OpenOriginal(res.Session.Path, e.GroupID, e.StoredName)
	return file, e.RelPath, err
}

func (s *server) singleDownload(w http.ResponseWriter, r *http.Request, res *Resources) {
	now := time.Now()
	if at := r.URL.Query().Get("at"); at != "" {
		t, err := time.Parse(time.RFC3339, at)
		if err != nil {
			s.result(w, r, nil, queryInvalid("at"))
			return
		}
		now = t
	}
	file, name, err := openSingleDownload(r.Context(), res, r.PathValue("id"), now)
	r.Context().Value(unlockKey{}).(func())()
	s.attachment(w, r, file, name, err)
}

func (s *server) attachment(w http.ResponseWriter, r *http.Request, file *os.File, name string, err error) {
	if errors.Is(err, fs.ErrNotExist) {
		writeError(w, 404, "notFound", "Download is unavailable.", "")
		return
	}
	if err != nil {
		s.failure(w, err)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		s.failure(w, err)
		return
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Cache-Control", "no-store")
	if t := mediaTypes[strings.ToLower(filepath.Ext(name))]; t != "" {
		w.Header().Set("Content-Type", t)
	} else if strings.HasSuffix(name, ".zip") {
		w.Header().Set("Content-Type", "application/zip")
	}
	http.ServeContent(w, r, name, info.ModTime(), file)
}
