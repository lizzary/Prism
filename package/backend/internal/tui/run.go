package tui

import (
	"context"
	"errors"

	tea "charm.land/bubbletea/v2"
)

// Run shows the terminal interface until ctx ends. The app ends ctx once its shutdown is complete, so the
// terminal stays up while Prism stops and shows how far it got. Operating-system signals are left to the app:
// it starts the same graceful shutdown for them.
func Run(ctx context.Context, app App, logs *Logs) error {
	m := newModel(app, logs)
	p := tea.NewProgram(m, tea.WithContext(ctx), tea.WithoutSignalHandler())
	go forward(ctx, p, app.Changed(), snapshotMsg{})
	go forward(ctx, p, logs.Updated(), logsMsg{})
	_, err := p.Run()
	if errors.Is(err, tea.ErrProgramKilled) && ctx.Err() != nil {
		return nil // the app finished stopping: that is how the terminal is meant to close
	}
	return err
}

// forward turns signals from the app into messages for the interface.
func forward(ctx context.Context, p *tea.Program, ch <-chan struct{}, msg tea.Msg) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-ch:
			p.Send(msg)
		}
	}
}
