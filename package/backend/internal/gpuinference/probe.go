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
	// Compute is the CUDA compute capability, such as "8.9". Memory is in bytes.
	Compute string `json:"compute,omitempty"`
	Memory  int64  `json:"memory,omitempty"`
}

// Rejected is an NVIDIA device the check found but cannot use for inference.
type Rejected struct {
	Ordinal int    `json:"ordinal"`
	Name    string `json:"name"`
	Compute string `json:"compute"`
	Memory  int64  `json:"memory"`
	Problem string `json:"problem"`
	Detail  string `json:"detail"`
}

// Environment is what the check found of NVIDIA's software, so that a check
// stopped by one missing part can still say how the others stand. Driver is
// the CUDA version the driver supports ("12.8"); CUDA lists the CUDA majors
// whose libraries are on the search path (looked for, not loaded); CuDNN is
// the CUDA major cuDNN 9 was built for, 0 when cuDNN 9 was not found.
type Environment struct {
	Driver string `json:"driver"`
	CUDA   []int  `json:"cuda"`
	CuDNN  int    `json:"cudnn"`
}

// Report is a completed check. When no device is usable, Problem names the
// reason: platform, driver, devices, driverOld, cuda, cudaOld, cudnn, toolkit,
// compute or device. Detail keeps the native diagnostic for troubleshooting.
type Report struct {
	Devices     []Device    `json:"devices"`
	Rejected    []Rejected  `json:"rejected"`
	Problem     string      `json:"problem,omitempty"`
	Detail      string      `json:"detail,omitempty"`
	Environment Environment `json:"environment"`
}

func emptyReport() Report {
	return Report{Devices: []Device{}, Rejected: []Rejected{}, Environment: Environment{CUDA: []int{}}}
}

// commonProblem names why every device was rejected: their shared problem, or
// "device" when the devices failed for different reasons.
func commonProblem(rejected []Rejected) string {
	if len(rejected) == 0 {
		return "devices"
	}
	for _, r := range rejected[1:] {
		if r.Problem != rejected[0].Problem {
			return "device"
		}
	}
	return rejected[0].Problem
}

// Probe confines driver initialization, CUDA contexts and cuDNN's process-wide
// DLL bindings to a disposable process. A stuck native call is cancellable.
func Probe(ctx context.Context) (Report, error) {
	if runtime.GOOS != "windows" {
		report := emptyReport()
		report.Problem = "platform"
		return report, ctx.Err()
	}
	exe, err := os.Executable()
	if err != nil {
		return Report{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--probe-nvidia")
	platform.HideWindow(cmd)
	b, err := cmd.Output()
	if ctx.Err() != nil {
		return Report{}, ctx.Err()
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return Report{}, fmt.Errorf("NVIDIA probe: %s", strings.TrimSpace(string(exit.Stderr)))
		}
		return Report{}, fmt.Errorf("NVIDIA probe: %w", err)
	}
	var report Report
	if err := json.Unmarshal(b, &report); err != nil {
		return Report{}, fmt.Errorf("NVIDIA probe output: %w", err)
	}
	if report.Devices == nil {
		report.Devices = []Device{}
	}
	if report.Rejected == nil {
		report.Rejected = []Rejected{}
	}
	if report.Environment.CUDA == nil {
		report.Environment.CUDA = []int{}
	}
	if len(report.Devices) == 0 && report.Problem == "" {
		report.Problem = commonProblem(report.Rejected)
	}
	return report, nil
}
