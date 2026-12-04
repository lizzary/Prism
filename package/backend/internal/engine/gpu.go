package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"prism/internal/platform"
)

// DetectGPU queries Win32_VideoController once at the caller's request.
// Device names are informational. Creating a CUDA session checks usability.
func DetectGPU(ctx context.Context) string {
	if runtime.GOOS != "windows" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	shell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, shell, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command",
		"[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false); (Get-CimInstance -ClassName Win32_VideoController -ErrorAction Stop).Name")
	platform.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	var names []string
	for line := range strings.Lines(string(out)) {
		if name := strings.TrimSpace(line); name != "" {
			names = append(names, name)
		}
	}
	return strings.Join(names, ", ")
}
