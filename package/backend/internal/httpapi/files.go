package httpapi

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"

	"prism/internal/gallery"
)

func (s *server) fileRoutes(mux *http.ServeMux) {
	s.withGallery(mux, "GET /api/files/{id}", func(w http.ResponseWriter, r *http.Request, g *gallery.Service) {
		v, err := g.File(r.Context(), r.PathValue("id"))
		s.result(w, r, v, err)
	})
	s.withGallery(mux, "PATCH /api/files/{id}", func(w http.ResponseWriter, r *http.Request, g *gallery.Service) {
		var body struct {
			UserTags jsontext.Value `json:"userTags"`
			Note     jsontext.Value `json:"note"`
			Color    jsontext.Value `json:"colorGroupId"`
		}
		if !decode(w, r, &body) {
			return
		}
		var p gallery.FilePatch
		if body.UserTags != nil {
			var tags []string
			if body.UserTags.Kind() != '[' || json.Unmarshal(body.UserTags, &tags) != nil {
				writeError(w, 400, "invalid", "Expected an array of tag names.", "userTags")
				return
			}
			p.UserTags = &tags
		}
		if body.Note != nil {
			var note string
			if body.Note.Kind() != '"' || json.Unmarshal(body.Note, &note) != nil {
				writeError(w, 400, "invalid", "Expected a note string.", "note")
				return
			}
			p.Note = &note
		}
		if body.Color != nil {
			p.SetColor = true
			if body.Color.Kind() != 'n' {
				var color string
				if body.Color.Kind() != '"' || json.Unmarshal(body.Color, &color) != nil {
					writeError(w, 400, "invalid", "Expected a color group ID or null.", "colorGroupId")
					return
				}
				p.ColorGroupID = &color
			}
		}
		v, err := g.EditFile(r.Context(), r.PathValue("id"), p)
		s.result(w, r, v, err)
	})
	s.withGallery(mux, "POST /api/files/summary", func(w http.ResponseWriter, r *http.Request, g *gallery.Service) {
		ids, ok := fileIDs(w, r)
		if !ok {
			return
		}
		v, err := g.Summary(r.Context(), ids)
		s.result(w, r, v, err)
	})
	s.withGallery(mux, "POST /api/files/tags", func(w http.ResponseWriter, r *http.Request, g *gallery.Service) {
		var body struct {
			IDs    []string `json:"ids"`
			Add    []string `json:"add"`
			Remove []string `json:"remove"`
		}
		if !decode(w, r, &body) {
			return
		}
		if body.IDs == nil {
			writeError(w, 400, "invalid", "Expected file IDs.", "ids")
			return
		}
		changed, err := g.BatchTags(r.Context(), body.IDs, body.Add, body.Remove)
		s.result(w, r, map[string]any{"ids": changed}, err)
	})
	s.withGallery(mux, "PUT /api/files/notes", func(w http.ResponseWriter, r *http.Request, g *gallery.Service) {
		var notes map[string]string
		if !decode(w, r, &notes) {
			return
		}
		previous, err := g.BatchNotes(r.Context(), notes)
		s.result(w, r, previous, err)
	})
	s.withGallery(mux, "POST /api/files/delete", func(w http.ResponseWriter, r *http.Request, g *gallery.Service) {
		ids, ok := fileIDs(w, r)
		if !ok {
			return
		}
		n, err := g.DeleteFiles(r.Context(), ids)
		s.result(w, r, map[string]int{"deleted": n}, err)
	})
	s.withGallery(mux, "POST /api/files/restore", func(w http.ResponseWriter, r *http.Request, g *gallery.Service) {
		ids, ok := fileIDs(w, r)
		if !ok {
			return
		}
		n, err := g.RestoreFiles(r.Context(), ids)
		s.result(w, r, map[string]int{"restored": n}, err)
	})
}

func fileIDs(w http.ResponseWriter, r *http.Request) ([]string, bool) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if !decode(w, r, &body) {
		return nil, false
	}
	if body.IDs == nil {
		writeError(w, 400, "invalid", "Expected file IDs.", "ids")
		return nil, false
	}
	return body.IDs, true
}
