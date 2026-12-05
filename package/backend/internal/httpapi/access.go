package httpapi

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net"
	"net/http"
	"strconv"

	"prism/internal/access"
)

// Browser access stays independent of gallery availability and MCP bearer auth.
type browserAccess interface {
	SessionValid(string) bool
	AccessStatus(context.Context, string) (any, error)
	Login(context.Context, string, string) (string, error)
	Lock(context.Context) error
	Password(context.Context, string, string, *string) (string, error)
	SetMCP(bool) error
	SetLAN(bool) error
	Setup(context.Context, string, string, bool, bool) (string, error)
}

const cookieName = "prism_session"

func sessionToken(r *http.Request) string {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return ""
	}
	return c.Value
}
func sessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	cookie := http.Cookie{Name: cookieName, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil}
	if token == "" {
		cookie.MaxAge = -1
	}
	http.SetCookie(w, &cookie)
}
func (s *server) sessionAllowed(r *http.Request) bool {
	if !s.app.PasswordEnabled() {
		return true
	}
	if r.Method == "POST" && r.URL.Path == "/api/session" || (r.Method == "GET" || r.Method == "HEAD") && r.URL.Path == "/api/access" {
		return true
	}
	return s.app.SessionValid(sessionToken(r))
}
func (s *server) accessRoutes(api, business *http.ServeMux) {
	auth := s.app
	api.HandleFunc("GET /api/access", func(w http.ResponseWriter, r *http.Request) {
		v, err := auth.AccessStatus(r.Context(), sessionToken(r))
		s.result(w, r, v, err)
	})
	api.HandleFunc("POST /api/session", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Password string `json:"password"`
		}
		if !decode(w, r, &body) {
			return
		}
		ip, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			ip = r.RemoteAddr
		}
		token, err := auth.Login(r.Context(), body.Password, ip)
		var limited access.RateLimited
		if errors.As(err, &limited) {
			w.Header().Set("Retry-After", strconv.Itoa(limited.RetryIn))
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusTooManyRequests)
			_ = json.MarshalWrite(w, struct {
				Error errorDetail `json:"error"`
			}{errorDetail{Code: "rateLimited", Message: err.Error(), RetryIn: &limited.RetryIn}})
			return
		}
		if err == nil && token != "" {
			sessionCookie(w, r, token)
		}
		s.result(w, r, nil, err)
	})
	api.HandleFunc("DELETE /api/session", func(w http.ResponseWriter, r *http.Request) {
		err := auth.Lock(r.Context())
		if err == nil {
			sessionCookie(w, r, "")
		}
		s.result(w, r, nil, err)
	})
	for _, method := range []string{"PUT", "DELETE"} {
		api.HandleFunc(method+" /api/access/password", func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Current string  `json:"current"`
				Next    *string `json:"next"`
			}
			if !decode(w, r, &body) {
				return
			}
			if method == "PUT" && body.Next == nil || method == "DELETE" && body.Next != nil {
				writeError(w, 400, "invalid", "Invalid password request.", "next")
				return
			}
			token, err := auth.Password(r.Context(), sessionToken(r), body.Current, body.Next)
			if err == nil {
				sessionCookie(w, r, token)
			}
			s.result(w, r, nil, err)
		})
	}
	for path, set := range map[string]func(bool) error{"server": auth.SetLAN, "mcp": auth.SetMCP} {
		api.HandleFunc("PUT /api/access/"+path, func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Enabled *bool `json:"enabled"`
			}
			if !decode(w, r, &body) {
				return
			}
			if body.Enabled == nil {
				writeError(w, 400, "invalid", "Expected enabled.", "enabled")
				return
			}
			s.result(w, r, nil, set(*body.Enabled))
		})
	}
	api.HandleFunc("POST /api/setup", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Password string `json:"password"`
			Server   *bool  `json:"server"`
			MCP      *bool  `json:"mcp"`
		}
		if !decode(w, r, &body) {
			return
		}
		if body.Server == nil || body.MCP == nil {
			writeError(w, 400, "invalid", "Expected server and mcp settings.", "body")
			return
		}
		token, err := auth.Setup(r.Context(), sessionToken(r), body.Password, *body.Server, *body.MCP)
		if err == nil && token != "" {
			sessionCookie(w, r, token)
		}
		s.result(w, r, nil, err)
	})
	s.withSession(business, "GET /api/mcp/keys", func(w http.ResponseWriter, r *http.Request, res *Resources) {
		v, err := access.ListKeys(r.Context(), res.Session.Store)
		s.result(w, r, v, err)
	})
	for _, route := range []string{"POST /api/mcp/keys", "PATCH /api/mcp/keys/{id}"} {
		s.withSession(business, route, func(w http.ResponseWriter, r *http.Request, res *Resources) {
			var body access.KeyInput
			if !decode(w, r, &body) {
				return
			}
			v, err := access.SaveKey(r.Context(), res.Session.Store, r.PathValue("id"), body)
			if err == nil {
				s.bus.Publish("mcp", nil)
			}
			if r.Method == "PATCH" {
				s.result(w, r, v.Key, err)
				return
			}
			s.result(w, r, v, err)
		})
	}
	s.withSession(business, "DELETE /api/mcp/keys/{id}", func(w http.ResponseWriter, r *http.Request, res *Resources) {
		err := access.DeleteKey(r.Context(), res.Session.Store, r.PathValue("id"))
		if err == nil {
			s.bus.Publish("mcp", nil)
		}
		s.result(w, r, nil, err)
	})
	s.withSession(business, "POST /api/mcp/keys/{id}/regenerate", func(w http.ResponseWriter, r *http.Request, res *Resources) {
		v, err := access.Regenerate(r.Context(), res.Session.Store, r.PathValue("id"))
		if err == nil {
			s.bus.Publish("mcp", nil)
		}
		s.result(w, r, v, err)
	})
}
