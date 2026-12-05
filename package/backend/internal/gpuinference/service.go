package gpuinference

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/gofrs/flock"
	"prism/internal/platform"
	"prism/internal/tasks"
)

// Option is a device that passed the latest check, with the ONNX Runtime
// release it needs and the size of that download in bytes.
type Option struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Ordinal  int    `json:"ordinal"`
	CUDA     int    `json:"cuda"`
	Compute  string `json:"compute"`
	Memory   int64  `json:"memory"`
	Runtime  string `json:"runtime"`
	Download int64  `json:"download"`
}

// Status is shared by GET /api/gpu-inference, the gpuInference live topic and
// the result of every GPU task. Problem, Detail and Environment explain a
// check that found no usable device (see Report); Installation describes the
// installed runtime.
type Status struct {
	Checked      bool          `json:"checked"`
	CheckedAt    *time.Time    `json:"checkedAt"`
	Available    bool          `json:"available"`
	Devices      []Option      `json:"devices"`
	Rejected     []Rejected    `json:"rejected"`
	Problem      string        `json:"problem"`
	Detail       string        `json:"detail"`
	Environment  Environment   `json:"environment"`
	Installed    bool          `json:"installed"`
	DeviceID     string        `json:"deviceId"`
	Installation *Installation `json:"installation"`
	TaskID       string        `json:"taskId"`
}

type stateConflict string

func (e stateConflict) Error() string { return string(e) }
func (e stateConflict) Code() string  { return "conflict" }

// Service manages the GPU runtime shared by all galleries in this installation.
type Service struct {
	dir       string
	scheduler *tasks.Scheduler
	change    func(context.Context, func() error) error
	probe     func(context.Context) (Report, error)
	verify    func(context.Context, string, int) error
	publish   func(Status)
	// announcing holds a status from its computation to its publication, so
	// statuses go out in the order they were taken and the last one is current.
	announcing sync.Mutex

	mu        sync.Mutex
	active    tasks.Handle
	checked   bool
	checkedAt time.Time
	report    Report
}

// New starts with the installation on disk and no check. publish receives
// every change of Status, beginning with the current one.
func New(dir string, scheduler *tasks.Scheduler, change func(context.Context, func() error) error, verify func(context.Context, string, int) error, publish func(Status)) *Service {
	if publish == nil {
		publish = func(Status) {}
	}
	s := &Service{dir: dir, scheduler: scheduler, change: change, probe: Probe, verify: verify, publish: publish, report: emptyReport()}
	s.announce()
	return s
}

func (s *Service) activeIDLocked() string {
	select {
	case <-s.active.Done:
		return ""
	default:
		return s.active.ID
	}
}

func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statusLocked()
}

func (s *Service) statusLocked() Status {
	st := Status{
		Checked: s.checked, Available: len(s.report.Devices) > 0,
		Devices: make([]Option, 0, len(s.report.Devices)), Rejected: slices.Clone(s.report.Rejected),
		Problem: s.report.Problem, Detail: s.report.Detail, TaskID: s.activeIDLocked(),
		Environment: s.report.Environment, Installation: installed(s.dir),
	}
	st.Environment.CUDA = append([]int{}, s.report.Environment.CUDA...)
	if st.Rejected == nil {
		st.Rejected = []Rejected{}
	}
	if s.checked {
		at := s.checkedAt
		st.CheckedAt = &at
	}
	for _, d := range s.report.Devices {
		version, size, _ := Download(d.CUDA)
		st.Devices = append(st.Devices, Option{
			ID: d.ID, Name: d.Name, Ordinal: d.Ordinal, CUDA: d.CUDA, Compute: d.Compute, Memory: d.Memory,
			Runtime: version, Download: size,
		})
	}
	if st.Installation != nil {
		st.Installed, st.DeviceID = true, st.Installation.DeviceID
		// A runtime installed before adapter names were recorded takes the
		// name from the latest check.
		if d, ok := findDevice(s.report.Devices, st.DeviceID); ok && st.Installation.Name == "" {
			st.Installation.Name = d.Name
		}
	}
	return st
}

// announce publishes the current status. Call it without holding mu.
func (s *Service) announce() {
	s.announcing.Lock()
	defer s.announcing.Unlock()
	s.publish(s.Status())
}

func findDevice(devices []Device, id string) (Device, bool) {
	for _, device := range devices {
		if device.ID == id {
			return device, true
		}
	}
	return Device{}, false
}

func (s *Service) Start(action, deviceID string) (string, error) {
	id, err := s.start(action, deviceID)
	if err == nil {
		s.announce()
	}
	return id, err
}

func (s *Service) start(action, deviceID string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.activeIDLocked() != "" {
		return "", stateConflict("a GPU inference task is already in progress")
	}
	spec := tasks.Spec{Type: "gpu-" + action}
	switch action {
	case "check", "remove":
	case "install", "redownload":
		current := installed(s.dir)
		device, checked := findDevice(s.report.Devices, deviceID)
		// The task checks the devices again before it downloads, so the
		// installed adapter can be downloaded again without a separate check.
		reinstall := action == "redownload" && current != nil && deviceID == current.DeviceID
		if !checked && !reinstall {
			return "", fmt.Errorf("%w: check for a compatible device before installation", ErrGPUUnavailable)
		}
		if current != nil && action == "install" {
			return "", stateConflict("GPU inference is already installed. Use redownload to replace it.")
		}
		spec.Unit, spec.Label = "bytes", device.Name
		if !checked {
			spec.Label = current.Name
		}
	default:
		return "", fmt.Errorf("unknown GPU inference action %q", action)
	}
	handle, err := s.scheduler.SubmitTracked(spec, func(ctx context.Context, progress *tasks.Progress) (any, error) {
		err := s.run(ctx, progress, action, deviceID)
		result := s.Status()
		result.TaskID = ""
		if err != nil {
			return result, fmt.Errorf("%w: %w", tasks.Failure{Code: "gpuUnavailable"}, err)
		}
		return result, nil
	})
	if err != nil {
		return "", err
	}
	s.active = handle
	// The task no longer counts as active once the scheduler has archived it.
	go func() {
		<-handle.Done
		s.announce()
	}()
	return handle.ID, nil
}

func (s *Service) refresh(ctx context.Context, check *tasks.Progress) ([]Device, error) {
	report, err := s.probe(ctx)
	if err == nil && check != nil {
		err = check.BeginCommit()
	}
	if err != nil {
		report = emptyReport()
	}
	s.mu.Lock()
	s.checked = err == nil
	s.checkedAt = time.Now()
	s.report = report
	s.mu.Unlock()
	s.announce()
	return report.Devices, err
}

func (s *Service) run(ctx context.Context, p *tasks.Progress, action, id string) error {
	if action == "check" {
		_, err := s.refresh(ctx, p)
		return err
	}
	return s.change(ctx, func() (err error) {
		// Multiple Prism instances can use the same installation with different
		// galleries. Only one may operate on the shared staging directory.
		if err := os.MkdirAll(s.dir, 0755); err != nil {
			return err
		}
		lockPath := filepath.Join(s.dir, LockName)
		if err := platform.CheckPrivateFile(lockPath); err != nil {
			return err
		}
		lock := flock.New(lockPath)
		ok, err := lock.TryLock()
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("another Prism instance is modifying GPU inference")
		}
		defer func() { err = errors.Join(err, lock.Unlock()) }()
		if action == "remove" {
			if err := p.BeginCommit(); err != nil {
				return err
			}
			return Remove(s.dir)
		}
		if _, exists := Installed(s.dir); exists && action == "install" {
			return stateConflict("GPU inference is already installed. Use redownload to replace it.")
		}
		devices, err := s.refresh(ctx, nil)
		if err != nil {
			return err
		}
		device, ok := findDevice(devices, id)
		if !ok {
			return fmt.Errorf("%w: the selected device is no longer available", ErrGPUUnavailable)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := Remove(s.dir); err != nil {
			return err
		}
		// Clearing the old runtime is visible at once: GPU loads wait for
		// this change, and the status no longer reports an installation.
		s.announce()
		var downloaded, size int64
		return Install(ctx, s.dir, device, func(done, total int64) {
			downloaded, size = done, total
			p.Report("downloading", done, total)
		}, func(ctx context.Context, stage string, ordinal int) error {
			p.Report("verifying", downloaded, size)
			if err := s.verify(ctx, stage, ordinal); err != nil {
				return err
			}
			return p.BeginCommit()
		})
	})
}
