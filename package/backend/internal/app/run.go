package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/charmbracelet/x/term"
	"prism/internal/config"
	"prism/internal/engine"
	"prism/internal/httpapi"
	"prism/internal/platform"
	"prism/internal/store"
	"prism/internal/tasks"
	"prism/internal/tui"
)

func Run(home string, plain bool, version string) error {
	ctx, force := context.WithCancel(context.Background())
	defer force()
	a := newApp(ctx, home, version, force)
	logs := tui.NewLogs(2000)
	uiCtx, endUI := context.WithCancel(context.Background())
	defer endUI()
	uiDone := make(chan error, 1)
	go func() {
		var err error
		if plain || !term.IsTerminal(os.Stdout.Fd()) || !term.IsTerminal(os.Stdin.Fd()) {
			err = tui.RunPlain(uiCtx, a, logs, os.Stdin, os.Stdout)
		} else {
			err = tui.Run(uiCtx, a, logs)
		}
		if uiCtx.Err() == nil {
			a.Quit()
		}
		uiDone <- err
	}()
	sig := make(chan os.Signal, 2)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)
	go func() {
		for {
			select {
			case <-uiCtx.Done():
				return
			case <-sig:
				a.Quit()
			}
		}
	}()
	done := make(chan error, 1)
	go func() { done <- a.serve(logs) }()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
	}
	endUI()
	return errors.Join(err, <-uiDone)
}

func (a *application) serve(logs *tui.Logs) (result error) {
	if err := a.op.Acquire(a.ctx, 1); err != nil {
		return err
	}
	// The terminal is already live. Keep it from modifying a partially initialized config.
	initializing := true
	defer func() {
		if initializing {
			a.op.Release(1)
		}
	}()
	c, err := config.Load(a.home)
	if err != nil {
		return fmt.Errorf("read config.toml: %w", err)
	}
	a.cfg = c
	file, err := openLog(a.home)
	if err != nil {
		return fmt.Errorf("open log: %w", err)
	}
	defer func() { result = errors.Join(result, file.Close()) }()
	a.logger = slog.New(slog.NewMultiHandler(logs.Handler(slog.LevelDebug), slog.NewJSONHandler(file, &slog.HandlerOptions{Level: slog.LevelDebug})))
	engine.SetONNXLogger(a.logger)
	defer engine.SetONNXLogger(nil)
	a.logger.Info("Starting Prism", "module", "app", "version", a.state.Version)
	store.Register()
	scheduler := tasks.New(tasks.Parallelism(c.Performance.Parallelism), a.bus, a.logger)
	a.mu.Lock()
	a.scheduler = scheduler
	a.mu.Unlock()
	a.initModels()
	defer func() { result = errors.Join(result, engine.Close()) }()
	defer a.models.Close()
	go func() {
		name := engine.DetectGPU(a.ctx)
		a.models.SetGPUName(name)
		a.update(func(s *tui.Snapshot) { s.GPU.Name = name })
	}()
	a.bus.Publish("snapshotLoading", false)
	sub := a.bus.Subscribe()
	defer sub.Close()
	go func() {
		for {
			select {
			case <-a.ctx.Done():
				return
			case <-sub.Ready():
				for _, event := range sub.Drain() {
					if event.Topic == "library" || event.Topic == "reset" {
						a.refreshCounts()
					}
					if event.Topic == "mcp" || event.Topic == "reset" {
						a.refreshAccess()
					}
				}
				a.notify()
			}
		}
	}()
	a.step(tui.Starting, tui.StepLibrary)
	if err = a.attach(a.ctx, c.Library.Path, nil); err != nil {
		a.problem(c.Library.Path, err)
	} else {
		a.publish()
		a.describe(a.ctx)
	}
	defer func() { result = errors.Join(result, a.closeGallery(context.WithoutCancel(a.ctx))) }()
	a.step(tui.Starting, tui.StepServer)
	frontend := httpapi.OpenFrontend(filepath.Join(a.home, "frontend"))
	defer func() { result = errors.Join(result, frontend.Close()) }()
	a.mu.Lock()
	a.frontend = frontend
	a.mu.Unlock()
	web := frontendStatus(frontend)
	if !web.Served {
		a.logger.Warn("Serving API only", "module", "httpapi", "reason", web.Detail)
	}
	listener, err := httpapi.Listen(a.ctx, c.Server.LAN, c.Server.Port)
	if err != nil {
		return err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	access := tui.Access{Port: port, URL: fmt.Sprintf("http://127.0.0.1:%d", port), LAN: c.Server.LAN, LANSaved: c.Server.LAN, Password: c.Security.Password != ""}
	access.MCP, access.MCPURL = c.MCP.Enabled, access.URL+"/mcp"
	if port != c.Server.Port {
		access.Wanted = c.Server.Port
	}
	addrs, err := platform.LANAddresses(port)
	if err != nil {
		a.logger.Warn("Reading network interfaces", "module", "platform", "error", err)
	}
	for _, address := range addrs {
		access.Addresses = append(access.Addresses, tui.Address{Name: address.Name, URL: address.URL, Wireless: address.Wireless})
	}
	deps := dependencies(a.ctx, filepath.Join(a.home, "dependence"))
	requests, cancelRequests := context.WithCancel(a.ctx)
	defer cancelRequests()
	stopStreams := make(chan struct{})
	srv := &http.Server{Handler: httpapi.New(a, a.bus, scheduler, frontend, c.Server.LAN, a.logger, stopStreams), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 90 * time.Second, BaseContext: func(net.Listener) context.Context { return requests }}
	serving := make(chan error, 1)
	a.update(func(s *tui.Snapshot) { s.Phase = tui.Running; s.Since = time.Now(); s.Access = access; s.Deps = deps })
	a.publishAccessLocked(a.ctx)
	go func() { serving <- srv.Serve(listener) }()
	a.op.Release(1)
	initializing = false
	a.logger.Info("Serving Prism", "module", "httpapi", "address", access.URL)
	if c.Server.OpenBrowser && !a.stopping.Load() {
		if err := a.OpenBrowser(); err != nil {
			a.logger.Warn("Opening browser", "module", "platform", "error", err)
		}
	}
	select {
	case <-a.quit:
	case err := <-serving:
		if !errors.Is(err, http.ErrServerClosed) {
			result = err
		}
		a.stopping.Store(true)
	}
	a.step(tui.Stopping, tui.StepRequests)
	drain, endDrain := context.WithTimeout(a.ctx, 5*time.Second)
	// The event stream has no natural end. Close its subscription on shutdown.
	close(stopStreams)
	if err := srv.Shutdown(drain); err != nil {
		a.logger.Warn("Ending remaining requests", "module", "httpapi", "error", err)
		_ = srv.Close()
	}
	endDrain()
	cancelRequests()
	a.step(tui.Stopping, tui.StepTasks)
	wait, endWait := context.WithTimeout(a.ctx, 10*time.Second)
	if err := scheduler.Shutdown(wait); err != nil {
		a.logger.Warn("Ending remaining tasks", "module", "tasks", "error", err)
	}
	endWait()
	a.step(tui.Stopping, tui.StepClose)
	// Finish any handler that was unwinding a switch before releasing the lock file.
	if err := a.op.Acquire(a.ctx, 1); err != nil {
		return err
	}
	defer a.op.Release(1)
	result = errors.Join(result, a.closeGallery(context.WithoutCancel(a.ctx)))
	a.step(tui.Stopping, tui.StepModels)
	a.logger.Info("Prism stopped", "module", "app")
	return result
}

func frontendStatus(f *httpapi.Frontend) tui.Web {
	served, reason, detail := f.Status()
	web := tui.Web{Served: served, Detail: detail}
	switch reason {
	case "missing":
		web.Reason = tui.WebMissing
	case "noIndex":
		web.Reason = tui.WebNoIndex
	case "unreadable":
		web.Reason = tui.WebUnreadable
	}
	return web
}
