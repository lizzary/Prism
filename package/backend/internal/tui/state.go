package tui

import "time"

// App is what the terminal needs from the server: a snapshot of its state, a signal when that state changes, and
// the handful of operations the terminal offers. The terminal never calls anything else; the app (the composition
// root) implements this. Every method must return quickly: an operation that takes time starts in the background
// and shows up in later snapshots.
type App interface {
	// Snapshot returns the current state. The terminal asks once a second and whenever Changed fires.
	Snapshot() Snapshot
	// Changed delivers a value when the state changed (tasks moved, a setting flipped, a model loaded). It may
	// coalesce: one signal for many changes is fine.
	Changed() <-chan struct{}

	OpenBrowser() error   // open Prism in the default browser (/open, o)
	SetLAN(on bool) error // save server mode; it applies on the next start (/lan on|off)
	SetMCP(on bool) error // turn the MCP service on or off, at once (/mcp on|off)
	ResetPassword() error // clear the password and sign every device out (/reset_pwd)
	Quit()                // begin a graceful shutdown; a second call stops without waiting
}

// Phase is where the server is in its life.
type Phase int

const (
	Starting Phase = iota // reading the config, opening the library, starting the web server
	Running               // serving (the library may still be unavailable: see Library.Problem)
	Stopping              // shutting down: Step says how far it got
)

// Startup and shutdown run through fixed steps; Snapshot.Step is the index of the one in progress.
const (
	StepConfig  = iota // reading config.toml
	StepLibrary        // opening the library
	StepServer         // starting the web server
)

const (
	StepRequests = iota // stop taking requests; wait for the ones in flight (up to 5 s)
	StepTasks           // cancel tasks and wait for them to stop (up to 10 s)
	StepClose           // close the library
	StepModels          // unload models
)

// Snapshot is everything the terminal shows. The app builds a fresh value each time; the terminal keeps it as is.
type Snapshot struct {
	Version  string
	Language string // "en" or "zh-CN": the open library's language setting ("" before it is known)
	Phase    Phase
	Step     int       // while Starting or Stopping
	Since    time.Time // when Prism started serving (zero until then)

	Access  Access
	Library Library
	Web     Web
	Deps    []Dependency // ONNX Runtime, llama.cpp, ffmpeg, in that order
	GPU     GPU
	Models  []Model // the models loaded right now (at most one per kind)
	Tasks   []Task  // running and queued tasks, then finished ones, newest first
}

// Access is how Prism can be reached.
type Access struct {
	URL       string    // this computer: http://127.0.0.1:<port>
	Port      int       // the port in use
	Wanted    int       // the configured port when it was taken and Prism moved up from it (0 when it was free)
	LAN       bool      // serving the local network right now
	LANSaved  bool      // the saved choice, applied on the next start
	Addresses []Address // where other devices on the network reach Prism, while LAN is on
	Password  bool      // opening Prism needs the password
	MCP       bool      // the MCP service is on
	MCPURL    string    // its endpoint
	MCPKeys   int       // keys that can use it
}

// Address is one network interface Prism listens on.
type Address struct {
	Name     string // as the system calls the interface ("Wi-Fi", "Ethernet 2")
	Wireless bool
	URL      string
}

// Library is the open database folder.
type Library struct {
	Path    string
	Size    int64 // bytes on disk; negative while still being counted
	Files   int
	Groups  int
	Problem *Problem // why the library could not be opened; nil when it is open
}

// Problem explains why the library is unavailable.
type Problem struct {
	Kind   ProblemKind
	Detail string // the underlying error, shown for ProblemOther
}

// ProblemKind is a known reason the library cannot open.
type ProblemKind int

const (
	ProblemLocked       ProblemKind = iota // another Prism has the folder open
	ProblemIncompatible                    // the database was made by an incompatible Prism
	ProblemAccess                          // the folder cannot be created, read or written
	ProblemOther
)

// Web is whether Prism serves the web app from frontend/ or runs as an API only.
type Web struct {
	Served bool
	Reason WebReason // why not, when not served
	Detail string
}

// WebReason is why the web app is not served.
type WebReason int

const (
	WebMissing    WebReason = iota // there is no frontend/ folder
	WebNoIndex                     // frontend/ has no index.html
	WebUnreadable                  // frontend/ could not be read (Detail has the error)
)

// Dependency is one runtime library in dependence/.
type Dependency struct {
	Name    string // "ONNX Runtime", "llama.cpp", "ffmpeg"
	Version string
	State   DepState
	Detail  string // for DepMismatch: the version Prism expects; for DepFailed: the error
}

// DepState is whether a dependency can be used.
type DepState int

const (
	DepOK DepState = iota
	DepMissing
	DepMismatch // present, but not the version Prism was built for
	DepFailed   // present, but it failed to load
)

// GPU is the graphics card the models may use.
type GPU struct {
	Name     string // the detected card; "" when there is none
	Enabled  bool   // the GPU setting
	Provider string // what the engine runs on: "CUDA", "DirectML", or "" for the CPU
}

// Model is a model loaded in memory.
type Model struct {
	Name     string
	Kind     ModelKind
	Device   string    // "CUDA", "DirectML" or "CPU"
	LastUsed time.Time // it unloads after five idle minutes
}

// ModelKind is the index a model builds.
type ModelKind int

const (
	Tagging   ModelKind = iota // tags
	Embedding                  // the image index (text-to-image and image-to-image search)
)

// Task is one background task. The fields carry the tasks module's own values.
type Task struct {
	ID       string
	Type     string // upload, import, index, reindex, export, download, model-download, snapshot, snapshot-export, snapshot-import
	State    string // queued, running, done, failed, canceled
	Stage    string // e.g. tagging, copying, downloading
	Label    string // the model, snapshot or source the task is about
	Groups   []string
	Done     int64 // processed so far
	Total    int64 // 0 when not yet known
	Bytes    bool  // Done and Total count bytes rather than files
	Queue    int   // place in its lane while queued (1 = next)
	Started  time.Time
	Finished time.Time
	Error    string // the error code when failed
}

// IdleUnload is how long a model may sit unused before it is unloaded.
const IdleUnload = 5 * time.Minute
