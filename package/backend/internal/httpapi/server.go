// Package httpapi exposes the browser API and the installed frontend.
package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"prism/internal/events"
	"prism/internal/gpuinference"
	"prism/internal/indexing"
	"prism/internal/models"
	"prism/internal/tasks"
)

// Application provides the process state and manages gallery lifetime during updates.
type Application interface {
	MCPEnabled() bool
	browserAccess
	DismissReminder(context.Context, string, bool) (indexing.ReminderOptions, error)
	ModelList() models.List
	GPUInference() gpuinference.Status
	StartGPUInference(context.Context, string, string) (string, error)
	DownloadModel(context.Context, string, bool) (string, error)
	UseModel(context.Context, string) (*string, error)
	Resources(context.Context) (*Resources, func(), error)
	Info() any
	Settings(context.Context) (any, error)
	PatchSettings(context.Context, []byte) (any, error)
	Switching() bool
	PasswordEnabled() bool
}

// Listen tries up to ten consecutive ports, only advancing on an address conflict.
func Listen(ctx context.Context, lan bool, port int) (net.Listener, error) {
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("invalid listen port %d", port)
	}
	host := "127.0.0.1"
	if lan {
		host = ""
	}
	var last error
	var config net.ListenConfig
	for p := port; p <= 65535 && p < port+10; p++ {
		addr := net.JoinHostPort(host, strconv.Itoa(p))
		listener, err := config.Listen(ctx, "tcp", addr)
		if err == nil {
			return listener, nil
		}
		if !errors.Is(err, syscall.EADDRINUSE) && !windowsAddressConflict(err) {
			return nil, fmt.Errorf("listen on %s: %w", addr, err)
		}
		last = err
	}
	return nil, fmt.Errorf("no free port between %d and %d: %w", port, min(port+9, 65535), last)
}

type server struct {
	app      Application
	bus      *events.Bus
	tasks    *tasks.Scheduler
	log      *slog.Logger
	stopping <-chan struct{}
}

func New(app Application, bus *events.Bus, scheduler *tasks.Scheduler, frontend *Frontend, lan bool, log *slog.Logger, stopping <-chan struct{}) http.Handler {
	s := &server{app: app, bus: bus, tasks: scheduler, log: log.With("module", "httpapi"), stopping: stopping}
	mux := http.NewServeMux()
	s.modelRoutes(mux)
	s.gpuInferenceRoutes(mux)
	mux.HandleFunc("GET /api/info", func(w http.ResponseWriter, r *http.Request) {
		s.result(w, r, app.Info(), nil)
	})
	mux.HandleFunc("GET /api/settings", func(w http.ResponseWriter, r *http.Request) {
		value, err := app.Settings(r.Context())
		s.result(w, r, value, err)
	})
	mux.HandleFunc("PATCH /api/settings", s.patchSettings)
	mux.HandleFunc("POST /api/index/reminder/{id}/dismiss", s.dismissReminder)
	mux.HandleFunc("GET /api/events", s.stream)
	mux.HandleFunc("GET /api/tasks", func(w http.ResponseWriter, r *http.Request) {
		s.result(w, r, s.tasks.Snapshot(), nil)
	})
	mux.HandleFunc("POST /api/tasks/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		s.result(w, r, nil, s.tasks.Cancel(r.PathValue("id")))
	})
	mux.HandleFunc("DELETE /api/tasks/history", func(w http.ResponseWriter, r *http.Request) {
		s.tasks.ClearHistory()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/fs/roots", s.roots)
	mux.HandleFunc("GET /api/fs/list", s.list)
	mux.HandleFunc("POST /api/fs/folders", s.createFolder)
	business := http.NewServeMux()
	s.accessRoutes(mux, business)
	mcp := s.mcpHandler()
	s.galleryRoutes(business)
	s.fileRoutes(business)
	s.uploadRoutes(business)
	s.mediaRoutes(business)
	s.exportRoutes(business)
	s.searchRoutes(business)
	s.indexRoutes(business)
	s.snapshotRoutes(business)
	s.statsRoutes(business)

	hosts := allowedHosts(lan)
	var sequence atomic.Uint64
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := sequence.Add(1)
		start := time.Now()
		w.Header().Set("X-Content-Type-Options", "nosniff")
		defer func() {
			s.log.Debug("request", "requestId", id, "method", r.Method, "path", r.URL.EscapedPath(), "duration", time.Since(start))
			if reason := recover(); reason != nil {
				if reason == http.ErrAbortHandler {
					panic(reason)
				}
				s.log.Error("request panic", "requestId", id, "panic", reason)
				writeError(w, 500, "internal", "Internal server error.", "")
			}
		}()
		host, valid := requestHost(r.Host)
		if !valid || !hosts[host] {
			writeError(w, 403, "forbidden", "Unrecognized request host.", "")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !validOrigin(r) {
			writeError(w, 403, "forbidden", "Request origin does not match the host.", "")
			return
		}
		if r.URL.Path == "/mcp" {
			mcp.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/media/") {
			if !s.sessionAllowed(r) {
				writeError(w, 401, "unauthorized", "A valid session is required.", "")
				return
			}
			if app.Switching() {
				writeError(w, 503, "switching", "The gallery is switching.", "")
				return
			}
			if _, pattern := business.Handler(r); pattern != "" {
				s.serveResources(w, r, business)
				return
			}
			_, pattern := mux.Handler(r)
			if pattern == "" {
				// Preserve the router's Allow header for a known resource with a wrong method.
				buf := &routeError{header: w.Header()}
				mux.ServeHTTP(buf, r)
				if buf.status != http.StatusMethodNotAllowed {
					business.ServeHTTP(buf, r)
				}
				if buf.status == http.StatusMethodNotAllowed {
					writeError(w, buf.status, "invalid", "Method is not allowed on this resource.", "")
				} else {
					writeError(w, 404, "notFound", "Resource not found.", "")
				}
				return
			}
			mux.ServeHTTP(w, r)
			return
		}
		frontend.serve(w, r, s.log)
	})
}

type routeError struct {
	header http.Header
	status int
}

func (r *routeError) Header() http.Header         { return r.header }
func (r *routeError) WriteHeader(status int)      { r.status = status }
func (r *routeError) Write(p []byte) (int, error) { return len(p), nil }

func allowedHosts(lan bool) map[string]bool {
	hosts := map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true}
	if name, err := os.Hostname(); err == nil && name != "" {
		name = strings.ToLower(name)
		hosts[name] = true
		hosts[name+".local"] = true
	}
	if lan {
		addresses, _ := net.InterfaceAddrs()
		for _, addr := range addresses {
			if network, ok := addr.(*net.IPNet); ok {
				hosts[network.IP.String()] = true
			}
		}
	}
	return hosts
}

func requestHost(authority string) (string, bool) {
	if host, port, err := net.SplitHostPort(authority); err == nil {
		n, err := strconv.Atoi(port)
		return strings.ToLower(host), err == nil && n >= 1 && n <= 65535
	}
	if authority == "[::1]" {
		return "::1", true
	}
	if raw, ok := strings.CutPrefix(authority, "["); ok && strings.HasSuffix(raw, "]") {
		ip := net.ParseIP(strings.TrimSuffix(raw, "]"))
		return ip.String(), ip != nil
	}
	return strings.ToLower(authority), !strings.ContainsAny(authority, ":/@[]")
}
