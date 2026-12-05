package httpapi

import (
	"compress/gzip"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"prism/internal/engine"
	"prism/internal/fsbrowse"
	"prism/internal/library"
	"prism/internal/tasks"
)

func validOrigin(r *http.Request) bool {
	values := r.Header.Values("Origin")
	if len(values) == 0 {
		return true
	}
	if len(values) != 1 {
		return false
	}
	u, err := url.Parse(values[0])
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if err != nil || u.Scheme != scheme || u.User != nil || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return false
	}
	return strings.EqualFold(normalizeAuthority(u.Host, scheme), normalizeAuthority(r.Host, scheme))
}

func normalizeAuthority(host, scheme string) string {
	if scheme == "http" {
		return strings.TrimSuffix(host, ":80")
	}
	return strings.TrimSuffix(host, ":443")
}

func acceptsGzip(header string) bool {
	wildcard := false
	for _, encoding := range strings.Split(header, ",") {
		name, options, _ := strings.Cut(strings.TrimSpace(encoding), ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") && strings.TrimSpace(name) != "*" {
			continue
		}
		enabled := true
		if options != "" {
			key, raw, ok := strings.Cut(strings.TrimSpace(options), "=")
			q, err := strconv.ParseFloat(raw, 64)
			enabled = ok && strings.EqualFold(key, "q") && err == nil && q > 0 && q <= 1
		}
		if strings.TrimSpace(name) != "*" {
			return enabled
		}
		wildcard = enabled
	}
	return wildcard
}

func (s *server) result(w http.ResponseWriter, r *http.Request, value any, err error) {
	if finish, ok := r.Context().Value(unlockKey{}).(func()); ok {
		finish()
	}
	if err != nil {
		s.failure(w, err)
		return
	}
	if value == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	data, err := json.Marshal(value, json.FormatNilSliceAsNull(true))
	if err != nil {
		s.failure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Add("Vary", "Accept-Encoding")
	if len(data) > 1024 && acceptsGzip(strings.Join(r.Header.Values("Accept-Encoding"), ",")) {
		w.Header().Set("Content-Encoding", "gzip")
		if r.Method == http.MethodHead {
			return
		}
		z := gzip.NewWriter(w)
		_, err = z.Write(data)
		err = errors.Join(err, z.Close())
	} else {
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		if r.Method == http.MethodHead {
			return
		}
		_, err = w.Write(data)
	}
	if err != nil {
		s.log.Debug("response write failed", "error", err)
	}
}

type errorDetail struct {
	Code     string   `json:"code"`
	Message  string   `json:"message"`
	Field    *string  `json:"field"`
	RetryIn  *int     `json:"retryIn"`
	Problems []string `json:"problems,omitzero"`
}

func writeError(w http.ResponseWriter, status int, code, message, field string) {
	writeErrorProblems(w, status, code, message, field, nil)
}

func writeErrorProblems(w http.ResponseWriter, status int, code, message, field string, problems []string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	var key *string
	if field != "" {
		key = &field
	}
	_ = json.MarshalWrite(w, struct {
		Error errorDetail `json:"error"`
	}{errorDetail{Code: code, Message: message, Field: key, Problems: problems}})
}

func (s *server) failure(w http.ResponseWriter, err error) {
	var coded interface{ Code() string }
	var field interface{ Field() string }
	var code, key string
	switch {
	case errors.Is(err, library.ErrBusy), errors.Is(err, tasks.ErrSessionPaused):
		code = "busy"
	case errors.Is(err, library.ErrClosed):
		code = "switching"
	case errors.Is(err, engine.ErrMissing):
		code = "engineMissing"
	case errors.Is(err, engine.ErrGPUUnavailable):
		code = "gpuUnavailable"
	case errors.As(err, &coded):
		code = coded.Code()
	case errors.Is(err, fsbrowse.ErrInvalid):
		code = "invalid"
	case errors.Is(err, fsbrowse.ErrNotFound), errors.Is(err, tasks.ErrNotFound):
		code = "notFound"
	case errors.Is(err, fsbrowse.ErrConflict), errors.Is(err, tasks.ErrConflict):
		code = "conflict"
	}
	if errors.As(err, &field) {
		key = field.Field()
	}
	var status int
	switch code {
	case "wrongPassword", "unauthorized":
		status = 401
	case "forbidden":
		status = 403
	case "invalid", "tooShort":
		status = 400
	case "conflict", "busy", "nothing", "groupMissing", "modelMissing", "imageModelMissing":
		status = 409
	case "notFound":
		status = 404
	case "diskFull":
		status = 507
	case "unsupported":
		status = 415
	case "unreadable":
		status = 422
	case "libraryUnavailable", "switching", "gpuUnavailable", "engineMissing":
		status = 503
	default:
		s.log.Error("request failed", "error", err)
		writeError(w, 500, "internal", "Internal server error.", "")
		return
	}
	var validation interface{ Problems() []string }
	if errors.As(err, &validation) {
		writeErrorProblems(w, status, code, err.Error(), key, validation.Problems())
		return
	}
	writeError(w, status, code, err.Error(), key)
}

func readObject(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if data, ok := r.Context().Value(bodyKey{}).([]byte); ok {
		return data, true
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20))
	if err != nil {
		writeError(w, 400, "invalid", "Could not read JSON object (maximum 8 MiB).", "body")
		return nil, false
	}
	obj := jsontext.Value(data)
	if obj.Kind() != '{' || !obj.IsValid() {
		writeError(w, 400, "invalid", "Expected a JSON object.", "body")
		return nil, false
	}
	return data, true
}

func (s *server) patchSettings(w http.ResponseWriter, r *http.Request) {
	data, ok := readObject(w, r)
	if !ok {
		return
	}
	settings, err := s.app.PatchSettings(r.Context(), data)
	s.result(w, r, settings, err)
}

func (s *server) roots(w http.ResponseWriter, r *http.Request) {
	roots, err := fsbrowse.Roots(r.Context())
	s.result(w, r, roots, err)
}

func (s *server) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var extensions []string
	for _, accept := range q["accept"] {
		extensions = append(extensions, strings.Split(accept, ",")...)
	}
	items, err := fsbrowse.List(r.Context(), q.Get("path"), extensions)
	s.result(w, r, items, err)
}

func (s *server) createFolder(w http.ResponseWriter, r *http.Request) {
	data, ok := readObject(w, r)
	if !ok {
		return
	}
	var input struct {
		Parent string `json:"parent"`
		Name   string `json:"name"`
	}
	if err := json.Unmarshal(data, &input, json.RejectUnknownMembers(true)); err != nil {
		writeError(w, 400, "invalid", "Expected parent and name strings.", "body")
		return
	}
	path, err := fsbrowse.Create(r.Context(), input.Parent, input.Name)
	s.result(w, r, map[string]string{"path": path}, err)
}
