// Package tui is Prism's terminal: the Bubble Tea interface the server shows by default, and the plain log mode
// it falls back to (--no_tui, or output that is not a terminal).
//
// The interface has a home page — the Prism mark, the state, where Prism can be opened, what it serves and runs
// on, its tasks and the latest log lines — and pages for the log, the tasks, access (with a QR code for phones)
// and help. A command line at the bottom takes slash commands (/log, /open, /lan on, /mcp off, /reset_pwd,
// /quit …) with a menu, completion and history; single keys on an empty line are shortcuts.
//
// The package draws and handles input only. It reads the app's state through App.Snapshot and calls the App's
// methods for the few operations it offers; the log reaches it through Logs, a bounded ring the app's slog
// handler writes into. It never touches the database or the domain modules.
package tui
