package gpuinference

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"prism/internal/platform"
)

type Device struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Ordinal int    `json:"ordinal"`
	CUDA    int    `json:"cuda"`
}

// ErrIncompatibleEnvironment distinguishes a completed negative check from a
// probe that could not run, timed out, or crashed in native code.
var ErrIncompatibleEnvironment = errors.New("no compatible NVIDIA environment")

// Probe confines driver initialization, CUDA contexts and cuDNN's process-wide
// DLL bindings to a disposable process. A stuck native call is cancellable.
func Probe(ctx context.Context) ([]Device, error) {
	if runtime.GOOS != "windows" {
		return []Device{}, ctx.Err()
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--probe-nvidia")
	platform.HideWindow(cmd)
	b, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return nil, fmt.Errorf("NVIDIA probe: %s", strings.TrimSpace(string(exit.Stderr)))
		}
		return nil, fmt.Errorf("NVIDIA probe: %w", err)
	}
	var devices []Device
	err = json.Unmarshal(b, &devices)
	return devices, err
}
