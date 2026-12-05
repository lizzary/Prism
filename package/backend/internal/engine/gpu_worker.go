package engine

import (
	"context"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"prism/internal/gpuinference"
	"prism/internal/platform"
)

type gpuModel struct {
	Directory, Path     string
	LockPath            string
	Device, Parallelism int
	DisabledOptimizers  []string
}

type gpuReply struct {
	Inputs, Outputs []Port
	Tensors         []Tensor
	Error           string
	Unavailable     bool
}

func (r gpuReply) err() error {
	if r.Error == "" {
		return nil
	}
	if r.Unavailable {
		return fmt.Errorf("%w: %s", ErrGPUUnavailable, strings.TrimPrefix(r.Error, ErrGPUUnavailable.Error()+": "))
	}
	return errors.New(r.Error)
}

type gpuProcess struct {
	cmd     *exec.Cmd
	input   io.WriteCloser
	encoder *gob.Encoder
	decoder *gob.Decoder
}

// A graph keeps its CUDA context and weights between calls. The parent never
// loads its DLLs, so waiting for the child to exit releases even native-library
// references kept alive by ORT or by the Windows loader.
type gpuSession struct {
	model   gpuModel
	process *gpuProcess
	usage   *flock.Flock
}

func lockGPUForUse(path string) (*flock.Flock, error) {
	if err := platform.CheckPrivateFile(path); err != nil {
		return nil, fmt.Errorf("%w: GPU installation lock: %w", ErrGPUUnavailable, err)
	}
	lock := flock.New(path)
	ok, err := lock.TryRLock()
	if err != nil {
		return nil, fmt.Errorf("%w: GPU installation lock: %w", ErrGPUUnavailable, err)
	}
	if !ok {
		return nil, fmt.Errorf("%w: GPU installation is changing", ErrGPUUnavailable)
	}
	return lock, nil
}

func openGPUWorker(dependence, path string, parallelism int, disabled []string) (*Session, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(dependence, gpuinference.LockName)
	usage, err := lockGPUForUse(lockPath)
	if err != nil {
		return nil, err
	}
	dir, device, err := gpuinference.Resolve(dependence)
	if err != nil {
		return nil, errors.Join(err, usage.Unlock())
	}
	w := &gpuSession{usage: usage, model: gpuModel{
		Directory: dir, Path: path, LockPath: lockPath, Device: device, Parallelism: parallelism, DisabledOptimizers: disabled,
	}}
	reply, err := w.start(context.Background())
	if err != nil {
		return nil, errors.Join(err, w.close())
	}
	return &Session{Inputs: reply.Inputs, Outputs: reply.Outputs, worker: w}, nil
}

func (w *gpuSession) start(ctx context.Context) (gpuReply, error) {
	var reply gpuReply
	exe, err := os.Executable()
	if err != nil {
		return reply, fmt.Errorf("%w: locate GPU worker: %w", ErrGPUUnavailable, err)
	}
	cmd := exec.Command(exe, "--gpu-worker")
	platform.HideWindow(cmd)
	// The GPU distribution and the app-local VC++ redistributables take
	// precedence over unrelated copies in other applications on PATH.
	search := strings.Join([]string{w.model.Directory, filepath.Dir(w.model.Directory), os.Getenv("PATH")}, string(os.PathListSeparator))
	cmd.Env = append(os.Environ(), "PATH="+search)
	cmd.Stderr = workerLog{}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return reply, fmt.Errorf("%w: GPU worker input: %w", ErrGPUUnavailable, err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return reply, fmt.Errorf("%w: GPU worker output: %w", ErrGPUUnavailable, err)
	}
	if err := cmd.Start(); err != nil {
		stdin.Close()
		stdout.Close()
		return reply, fmt.Errorf("%w: starting GPU worker: %w", ErrGPUUnavailable, err)
	}
	p := &gpuProcess{cmd: cmd, input: stdin, encoder: gob.NewEncoder(stdin), decoder: gob.NewDecoder(stdout)}
	w.process = p
	// A stuck native initializer cannot hold an installation change forever.
	loadCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if err := w.exchange(loadCtx, w.model, &reply); err != nil {
		return reply, err
	}
	if err := reply.err(); err != nil {
		w.stopProcess()
		return reply, err
	}
	return reply, nil
}

type workerLog struct{}

func (workerLog) Write(p []byte) (int, error) {
	if logger := onnxLogger.Load(); logger != nil {
		logger.Warn("GPU worker", "detail", strings.TrimSpace(string(p)))
	}
	return len(p), nil
}

// Calls are serialized by Session.mu. Cancellation kills and reaps the child.
// A subsequent inference starts a fresh worker for the still-borrowed graph.
func (w *gpuSession) exchange(ctx context.Context, request any, reply *gpuReply) error {
	p := w.process
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		p.cmd.Process.Kill()
		close(interrupted)
	})
	err := p.encoder.Encode(request)
	if err == nil {
		err = p.decoder.Decode(reply)
	}
	if !stop() {
		<-interrupted
	}
	if err != nil || ctx.Err() != nil {
		w.stopProcess()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: GPU worker communication: %v", ErrGPUUnavailable, err)
	}
	return nil
}

func (w *gpuSession) run(ctx context.Context, inputs []Tensor) ([]Tensor, error) {
	if w.process == nil {
		if _, err := w.start(ctx); err != nil {
			return nil, err
		}
	}
	var reply gpuReply
	if err := w.exchange(ctx, inputs, &reply); err != nil {
		return nil, err
	}
	return reply.Tensors, reply.err()
}

func (w *gpuSession) close() error {
	err := w.stopProcess()
	if w.usage != nil {
		err = errors.Join(err, w.usage.Unlock())
		w.usage = nil
	}
	return err
}

func (w *gpuSession) stopProcess() error {
	p := w.process
	if p == nil {
		return nil
	}
	w.process = nil
	p.input.Close()
	timeout := time.AfterFunc(5*time.Second, func() { p.cmd.Process.Kill() })
	defer timeout.Stop()
	return p.cmd.Wait()
}

// RunGPUWorker is the private child entry point. The stream belongs entirely
// to the parent; EOF signals unload or parent exit without opening a gallery.
func RunGPUWorker(input io.Reader, output io.Writer) error {
	decode, encode := gob.NewDecoder(input), gob.NewEncoder(output)
	var model gpuModel
	if err := decode.Decode(&model); err != nil {
		return err
	}
	if model.Device < 0 {
		return errors.New("invalid CUDA device ordinal")
	}
	SetONNXLogger(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if model.Path == "" {
		var reply gpuReply
		if err := verifyGPUModel(model); err != nil {
			reply.Error, reply.Unavailable = err.Error(), true
		}
		return encode.Encode(reply)
	}
	if model.LockPath != "" {
		// Keep the DLLs protected even if the parent exits during an in-flight
		// kernel. The child closes the graph before dropping this second lease.
		usage, err := lockGPUForUse(model.LockPath)
		if err != nil {
			return encode.Encode(gpuReply{Error: err.Error(), Unavailable: true})
		}
		defer usage.Unlock()
	}
	native, err := openNativeONNX(model.Directory, model.Path, model.Device, model.Parallelism, model.DisabledOptimizers)
	if err != nil {
		return encode.Encode(gpuReply{Error: err.Error(), Unavailable: errors.Is(err, ErrGPUUnavailable) || errors.Is(err, ErrMissing)})
	}
	defer Close()
	defer native.Close()
	if err := encode.Encode(gpuReply{Inputs: native.Inputs, Outputs: native.Outputs}); err != nil {
		return err
	}
	for {
		var inputs []Tensor
		if err := decode.Decode(&inputs); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		outputs, err := native.Run(context.Background(), inputs)
		reply := gpuReply{Tensors: outputs}
		if err != nil {
			err = sessionError(true, err)
			reply.Error = err.Error()
			reply.Unavailable = errors.Is(err, ErrGPUUnavailable)
		}
		if err := encode.Encode(reply); err != nil {
			return err
		}
	}
}
