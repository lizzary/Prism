package app

import (
	"context"
	"fmt"
	"net/url"
	"time"

	"prism/internal/access"
	"prism/internal/config"
	"prism/internal/tui"
)

func (a *application) SessionValid(token string) bool {
	return a.auth.Valid(token)
}
func (a *application) MCPEnabled() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.state.Access.MCP
}

type accessStatus struct {
	Locked   bool           `json:"locked"`
	FirstRun bool           `json:"firstRun"`
	Password passwordStatus `json:"password"`
	Server   serverStatus   `json:"server"`
	MCP      mcpStatus      `json:"mcp"`
}
type passwordStatus struct {
	Enabled   bool    `json:"enabled"`
	ChangedAt *string `json:"changedAt"`
	MinLength int     `json:"minLength"`
}
type serverStatus struct {
	Enabled   bool             `json:"enabled"`
	Running   bool             `json:"running"`
	Port      int              `json:"port"`
	Addresses []networkAddress `json:"addresses"`
}
type networkAddress struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	URL  string `json:"url"`
	IP   string `json:"ip"`
}
type mcpStatus struct {
	Enabled    bool    `json:"enabled"`
	Endpoint   string  `json:"endpoint"`
	Keys       int     `json:"keys"`
	LastUsedAt *string `json:"lastUsedAt"`
}

func (a *application) describeAccess(ctx context.Context) (accessStatus, error) {
	cfg := a.cfg
	a.mu.RLock()
	state := a.state.Access
	a.mu.RUnlock()
	port := state.Port
	if port == 0 {
		port = cfg.Server.Port
	}
	addrs := make([]networkAddress, 0, len(state.Addresses))
	for _, entry := range state.Addresses {
		u, err := url.Parse(entry.URL)
		if err != nil {
			return accessStatus{}, err
		}
		kind := "ethernet"
		if entry.Wireless {
			kind = "wifi"
		}
		addrs = append(addrs, networkAddress{ID: entry.Name + "/" + u.Hostname(), Name: entry.Name, Kind: kind, URL: entry.URL, IP: u.Hostname()})
	}
	var count int
	var last *string
	if a.session != nil {
		var err error
		count, last, err = access.KeySummary(ctx, a.session.Store)
		if err != nil {
			return accessStatus{}, err
		}
	}
	var changed *string
	if cfg.Security.Password != "" && cfg.Security.PasswordChangedAt != "" {
		changed = &cfg.Security.PasswordChangedAt
	}
	endpoint := fmt.Sprintf("http://127.0.0.1:%d/mcp", port)
	return accessStatus{
		FirstRun: !cfg.Setup.Done,
		Password: passwordStatus{Enabled: cfg.Security.Password != "", ChangedAt: changed, MinLength: access.MinPassword},
		Server:   serverStatus{Enabled: cfg.Server.LAN, Running: state.LAN, Port: port, Addresses: addrs},
		MCP:      mcpStatus{Enabled: cfg.MCP.Enabled, Endpoint: endpoint, Keys: count, LastUsedAt: last},
	}, nil
}
func (a *application) AccessStatus(ctx context.Context, token string) (any, error) {
	if err := a.lock(ctx); err != nil {
		return nil, err
	}
	defer a.op.Release(1)
	if a.cfg.Security.Password != "" && !a.auth.Valid(token) {
		return access.LockedStatus(), nil
	}
	return a.describeAccess(ctx)
}
func (a *application) publishAccessLocked(ctx context.Context) {
	// Publish the new guard before doing any database I/O.
	a.auth.SetCredential(a.cfg.Security.Password)
	a.update(func(s *tui.Snapshot) {
		s.Access.LANSaved = a.cfg.Server.LAN
		s.Access.MCP = a.cfg.MCP.Enabled
		s.Access.Password = a.cfg.Security.Password != ""
	})
	status, err := a.describeAccess(ctx)
	if err != nil {
		a.logger.Error("Reading access status", "module", "access", "error", err)
		// Wake existing streams even when a broken gallery cannot supply key counts.
		a.bus.Publish("access", nil)
		return
	}
	a.update(func(s *tui.Snapshot) {
		s.Access.MCPKeys = status.MCP.Keys
		s.Access.MCPURL = status.MCP.Endpoint
	})
	a.bus.Publish("access", status)
}
func (a *application) refreshAccess() {
	// A reset may arrive before the switch has released the old gallery.
	if a.op.Acquire(a.ctx, 1) != nil {
		return
	}
	defer a.op.Release(1)
	if !a.stopping.Load() {
		a.publishAccessLocked(a.ctx)
	}
}
func (a *application) Login(ctx context.Context, password, ip string) (string, error) {
	return a.auth.Login(ctx, a.quit, password, ip)
}
func (a *application) Lock(ctx context.Context) error {
	if err := a.lock(ctx); err != nil {
		return err
	}
	defer a.op.Release(1)
	a.auth.Lock()
	a.publishAccessLocked(ctx)
	return nil
}

func (a *application) Password(ctx context.Context, token, current string, next *string) (string, error) {
	if err := a.lock(ctx); err != nil {
		return "", err
	}
	defer a.op.Release(1)
	cfg := a.cfg
	if err := access.CheckPassword(cfg.Security.Password, current); err != nil {
		return "", err
	}
	cfg.Security.Password = ""
	cfg.Security.PasswordChangedAt = ""
	if next != nil {
		hash, err := access.HashPassword(*next)
		if err != nil {
			return "", err
		}
		cfg.Security.Password = hash
		cfg.Security.PasswordChangedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if err := config.Save(a.home, cfg); err != nil {
		return "", err
	}
	a.cfg = cfg
	if next == nil {
		a.auth.Lock()
		token = ""
	} else {
		token = a.auth.Rotate(token, cfg.Security.Password)
	}
	a.publishAccessLocked(ctx)
	return token, nil
}

func (a *application) Setup(ctx context.Context, token, password string, lan, mcp bool) (string, error) {
	if err := a.lock(ctx); err != nil {
		return "", err
	}
	defer a.op.Release(1)
	cfg := a.cfg
	if cfg.Setup.Done {
		return "", access.ErrSetupDone
	}
	if cfg.Security.Password != "" && !a.auth.Valid(token) {
		return "", access.ErrUnauthorized
	}
	if password != "" {
		hash, err := access.HashPassword(password)
		if err != nil {
			return "", err
		}
		cfg.Security.Password = hash
		cfg.Security.PasswordChangedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	cfg.Setup.Done = true
	cfg.Server.LAN = lan
	cfg.MCP.Enabled = mcp
	if err := config.Save(a.home, cfg); err != nil {
		return "", err
	}
	a.cfg = cfg
	if password != "" {
		token = a.auth.Rotate(token, cfg.Security.Password)
	}
	a.publishAccessLocked(ctx)
	a.bus.Publish("mcp", nil)
	return token, nil
}

func (a *application) SetLAN(on bool) error {
	return a.changeMachine(func(c *config.Config) { c.Server.LAN = on }, false)
}
func (a *application) SetMCP(on bool) error {
	return a.changeMachine(func(c *config.Config) { c.MCP.Enabled = on }, false)
}
func (a *application) ResetPassword() error {
	return a.changeMachine(func(c *config.Config) { c.Security.Password = ""; c.Security.PasswordChangedAt = "" }, true)
}
func (a *application) changeMachine(edit func(*config.Config), reset bool) error {
	if !a.op.TryAcquire(1) {
		return &failure{"busy", "", fmt.Errorf("server is busy")}
	}
	defer a.op.Release(1)
	if a.cfg.Library.Path == "" || a.stopping.Load() {
		return &failure{"busy", "", fmt.Errorf("server is not ready")}
	}
	c := a.cfg
	edit(&c)
	if err := config.Save(a.home, c); err != nil {
		return err
	}
	mcpChanged := a.cfg.MCP.Enabled != c.MCP.Enabled
	a.cfg = c
	if reset {
		a.auth.Lock()
	}
	a.publishAccessLocked(a.ctx)
	if mcpChanged {
		a.bus.Publish("mcp", nil)
	}
	return nil
}
