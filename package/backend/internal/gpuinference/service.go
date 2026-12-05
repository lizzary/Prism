package gpuinference

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/gofrs/flock"
	"prism/internal/platform"
	"prism/internal/tasks"
)

type Status struct {
	Checked   bool     `json:"checked"`
	Available bool     `json:"available"`
	Devices   []Device `json:"devices"`
	Installed bool     `json:"installed"`
	DeviceID  string   `json:"deviceId"`
	TaskID    string   `json:"taskId"`
}

type stateConflict string

func (e stateConflict) Error() string { return string(e) }
func (e stateConflict) Code() string  { return "conflict" }

// Service manages the GPU runtime shared by all galleries in this installation.
type Service struct {
	dir       string
	scheduler *tasks.Scheduler
	change    func(context.Context, func() error) error
	probe     func(context.Context) ([]Device, error)
	verify    func(context.Context, string, int) error

	mu      sync.Mutex
	active  tasks.Handle
	checked bool
	devices []Device
}

func New(dir string, scheduler *tasks.Scheduler, change func(context.Context, func() error) error, verify func(context.Context, string, int) error) *Service {
	return &Service{dir: dir, scheduler: scheduler, change: change, probe: Probe, verify: verify}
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
	id, installed := Installed(s.dir)
	return Status{
		Checked: s.checked, Available: len(s.devices) > 0, Devices: append([]Device{}, s.devices...),
		Installed: installed, DeviceID: id, TaskID: s.activeIDLocked(),
	}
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
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.activeIDLocked() != "" {
		return "", stateConflict("a GPU inference task is already in progress")
	}
	spec := tasks.Spec{Type: "gpu-" + action}
	switch action {
	case "check", "remove":
	case "install", "redownload":
		if _, ok := findDevice(s.devices, deviceID); !ok {
			return "", fmt.Errorf("%w: check for a compatible device before installation", ErrGPUUnavailable)
		}
		if _, ok := Installed(s.dir); ok && action == "install" {
			return "", stateConflict("GPU inference is already installed. Use redownload to replace it.")
		}
		spec.Unit = "bytes"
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
	return handle.ID, nil
}

func (s *Service) refresh(ctx context.Context, check *tasks.Progress) ([]Device, error) {
	devices, err := s.probe(ctx)
	if err == nil && check != nil {
		err = check.BeginCommit()
	}
	if err != nil {
		devices = nil
	}
	s.mu.Lock()
	s.checked = err == nil
	s.devices = slices.Clone(devices)
	s.mu.Unlock()
	return devices, err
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
