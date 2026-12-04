package httpapi

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"strconv"

	"prism/internal/gallery"
)

type galleryQuery func(*gallery.Service, *http.Request) (any, error)

func (s *server) galleryQuery(mux *http.ServeMux, pattern string, fn galleryQuery) {
	s.withGallery(mux, pattern, func(w http.ResponseWriter, r *http.Request, g *gallery.Service) {
		v, err := fn(g, r)
		s.result(w, r, v, err)
	})
}

func galleryInput[T any](s *server, mux *http.ServeMux, pattern string, fn func(context.Context, *gallery.Service, string, T) (any, error)) {
	s.withGallery(mux, pattern, func(w http.ResponseWriter, r *http.Request, g *gallery.Service) {
		var in T
		if !decode(w, r, &in) {
			return
		}
		v, err := fn(r.Context(), g, r.PathValue("id"), in)
		s.result(w, r, v, err)
	})
}

type queryInvalid string

func (e queryInvalid) Error() string { return "Invalid " + string(e) }

func (e queryInvalid) Field() string { return string(e) }

func (e queryInvalid) Code() string { return "invalid" }

func integer(r *http.Request, key string, fallback int) (int, error) {
	if !r.URL.Query().Has(key) {
		return fallback, nil
	}
	v, err := strconv.Atoi(r.URL.Query().Get(key))
	if err != nil || v < 0 {
		return 0, queryInvalid(key)
	}
	return v, nil
}

func (s *server) galleryRoutes(mux *http.ServeMux) {
	s.galleryQuery(mux, "GET /api/home", func(g *gallery.Service, r *http.Request) (any, error) { return g.Home(r.Context(), false) })
	s.galleryQuery(mux, "GET /api/groups", func(g *gallery.Service, r *http.Request) (any, error) { return g.Home(r.Context(), true) })
	for pattern, kind := range map[string]string{"PUT /api/home/view": "home", "PUT /api/groups/{id}/view": "view", "PUT /api/groups/{id}/board": "board"} {
		s.withGallery(mux, pattern, func(w http.ResponseWriter, r *http.Request, g *gallery.Service) {
			doc, ok := readObject(w, r)
			if !ok {
				return
			}
			s.result(w, r, nil, g.SavePreference(r.Context(), r.PathValue("id"), kind, doc))
		})
	}
	galleryInput(s, mux, "POST /api/groups", func(ctx context.Context, g *gallery.Service, id string, in struct {
		Name string `json:"name"`
	}) (any, error) {
		return g.CreateGroup(ctx, in.Name)
	})
	galleryInput(s, mux, "PATCH /api/groups/{id}", func(ctx context.Context, g *gallery.Service, id string, in struct {
		Name   *string        `json:"name"`
		Covers jsontext.Value `json:"covers"`
	}) (any, error) {
		var covers *[]string
		if in.Covers != nil {
			var ids []string
			if err := json.Unmarshal(in.Covers, &ids); err != nil {
				return nil, queryInvalid("covers")
			}
			covers = &ids
		}
		return g.PatchGroup(ctx, id, in.Name, covers)
	})
	s.galleryQuery(mux, "DELETE /api/groups/{id}", func(g *gallery.Service, r *http.Request) (any, error) {
		n, err := g.DeleteGroup(r.Context(), r.PathValue("id"))
		return map[string]int{"deleted": n}, err
	})
	galleryInput(s, mux, "PUT /api/groups/order", func(ctx context.Context, g *gallery.Service, _ string, in struct {
		IDs []string `json:"ids"`
	}) (any, error) {
		return nil, g.OrderGroups(ctx, in.IDs)
	})
	s.galleryQuery(mux, "GET /api/groups/{id}/page", func(g *gallery.Service, r *http.Request) (any, error) {
		since, err := integer(r, "since", 0)
		if err != nil {
			return nil, err
		}
		return g.Page(r.Context(), r.PathValue("id"), int64(since))
	})
	s.galleryQuery(mux, "GET /api/groups/{id}/pictures", func(g *gallery.Service, r *http.Request) (any, error) {
		cursor, err := integer(r, "cursor", 0)
		if err != nil {
			return nil, err
		}
		limit, err := integer(r, "limit", 100)
		if err != nil {
			return nil, err
		}
		return g.Pictures(r.Context(), r.PathValue("id"), cursor, limit)
	})
	s.galleryQuery(mux, "GET /api/color-groups", func(g *gallery.Service, r *http.Request) (any, error) { return g.AllColors(r.Context()) })
	s.galleryQuery(mux, "GET /api/random", func(g *gallery.Service, r *http.Request) (any, error) {
		return g.Random(r.Context(), r.URL.Query().Get("exclude"), 1, false)
	})
	s.galleryQuery(mux, "GET /api/random/sample", func(g *gallery.Service, r *http.Request) (any, error) {
		n, err := integer(r, "n", 8)
		if err != nil {
			return nil, err
		}
		return g.Random(r.Context(), "", n, true)
	})
	s.galleryQuery(mux, "POST /api/files/{id}/viewed", func(g *gallery.Service, r *http.Request) (any, error) {
		return nil, g.Viewed(r.Context(), r.PathValue("id"))
	})
	s.galleryQuery(mux, "GET /api/groups/{id}/color-configs", func(g *gallery.Service, r *http.Request) (any, error) {
		return g.ColorConfigs(r.Context(), r.PathValue("id"))
	})
	galleryInput(s, mux, "PUT /api/groups/{id}/color-configs", func(ctx context.Context, g *gallery.Service, id string, in struct {
		Configs []gallery.ColorConfig `json:"configs"`
		Active  jsontext.Value        `json:"activeConfigId"`
	}) (any, error) {
		var active *string
		if err := json.Unmarshal(in.Active, &active); err != nil {
			return nil, queryInvalid("activeConfigId")
		}
		return g.SaveConfigs(ctx, id, in.Configs, active)
	})
	galleryInput(s, mux, "PUT /api/groups/{id}/active-config", func(ctx context.Context, g *gallery.Service, id string, in struct {
		ConfigID jsontext.Value `json:"configId"`
	}) (any, error) {
		var cfg *string
		if err := json.Unmarshal(in.ConfigID, &cfg); err != nil {
			return nil, queryInvalid("configId")
		}
		return nil, g.SetActive(ctx, id, cfg)
	})
	galleryInput(s, mux, "PUT /api/groups/{id}/arrangement", func(ctx context.Context, g *gallery.Service, id string, in struct {
		Order  []string           `json:"order"`
		Colors map[string]*string `json:"colors"`
	}) (any, error) {
		return nil, g.Arrange(ctx, id, in.Order, in.Colors)
	})
	galleryInput(s, mux, "PUT /api/color-configs/{id}/order", func(ctx context.Context, g *gallery.Service, id string, in struct {
		IDs []string `json:"colorGroupIds"`
	}) (any, error) {
		if in.IDs == nil {
			return nil, queryInvalid("colorGroupIds")
		}
		return nil, g.OrderColors(ctx, id, in.IDs)
	})
	galleryInput(s, mux, "POST /api/color-configs/{id}/color-groups", func(ctx context.Context, g *gallery.Service, id string, in gallery.NewColor) (any, error) {
		return g.CreateColor(ctx, id, in)
	})
	galleryInput(s, mux, "PATCH /api/color-groups/{id}", func(ctx context.Context, g *gallery.Service, id string, in struct {
		Name  *string `json:"name"`
		Color *string `json:"color"`
	}) (any, error) {
		return nil, g.EditColor(ctx, id, in.Name, in.Color)
	})
	s.galleryQuery(mux, "DELETE /api/color-groups/{id}", func(g *gallery.Service, r *http.Request) (any, error) {
		return g.DeleteColor(r.Context(), r.PathValue("id"))
	})
}
