package httpapi

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// Frontend holds a confined handle to the installed web bundle. Errors reading
// the installation disable static serving while keeping the API reachable.
type Frontend struct {
	mu     sync.RWMutex
	root   *os.Root
	reason string
	detail string
}

func OpenFrontend(dir string) *Frontend {
	f := new(Frontend)
	root, err := os.OpenRoot(dir)
	if err != nil {
		f.reason = "unreadable"
		if errors.Is(err, fs.ErrNotExist) {
			f.reason = "missing"
		}
		f.detail = err.Error()
		return f
	}
	f.root = root
	index, err := root.Open("index.html")
	if err == nil {
		var info os.FileInfo
		info, err = index.Stat()
		if err == nil && !info.Mode().IsRegular() {
			err = fmt.Errorf("index.html is not a regular file")
		}
		if err == nil {
			_, err = io.Copy(io.Discard, index)
		}
		err = errors.Join(err, index.Close())
	}
	if err != nil {
		f.reason = "unreadable"
		if errors.Is(err, fs.ErrNotExist) {
			f.reason = "noIndex"
		}
		f.detail = err.Error()
	}
	return f
}

func (f *Frontend) Status() (served bool, reason string, detail string) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.reason == "", f.reason, f.detail
}

func (f *Frontend) Close() error {
	if f.root != nil {
		return f.root.Close()
	}
	return nil
}

var hashedFilename = regexp.MustCompile(`[-.][a-zA-Z0-9_-]{8,}\.[a-zA-Z0-9]+$`)

func (f *Frontend) serve(w http.ResponseWriter, r *http.Request, log *slog.Logger) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, 405, "invalid", "Method is not allowed on this resource.", "")
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" {
		name = "index.html"
	}
	served, _, _ := f.Status()
	if !served {
		apiOnly(w, r)
		return
	}
	local, err := filepath.Localize(name)
	if err != nil || !fs.ValidPath(name) || name == "." || strings.Contains(name, `\`) {
		writeError(w, 404, "notFound", "Resource not found.", "")
		return
	}
	file, err := f.root.Open(local)
	if err == nil {
		defer file.Close()
		info, statErr := file.Stat()
		if statErr == nil {
			if !info.Mode().IsRegular() {
				if name != "index.html" {
					writeError(w, 404, "notFound", "Resource not found.", "")
					return
				}
				statErr = errors.New("index.html is not a regular file")
			} else {
				if name == "index.html" {
					w.Header().Set("Cache-Control", "no-store")
				} else if strings.HasPrefix(name, "assets/") && hashedFilename.MatchString(path.Base(name)) {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					w.Header().Set("Cache-Control", "no-cache")
				}
				http.ServeContent(w, r, name, info.ModTime(), file)
				return
			}
		}
		err = statErr
	}
	if name != "index.html" && !errors.Is(err, fs.ErrPermission) {
		writeError(w, 404, "notFound", "Resource not found.", "")
		return
	}
	f.mu.Lock()
	f.reason, f.detail = "unreadable", err.Error()
	f.mu.Unlock()
	log.Warn("frontend unavailable, serving API only", "error", err)
	apiOnly(w, r)
}

func apiOnly(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		writeError(w, 404, "notFound", "Resource not found.", "")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, "Prism is running in API-only mode.\n")
	}
}
