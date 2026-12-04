package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"prism/internal/platform"
	"prism/internal/tui"
)

// Probe only the installed files. The inference drivers and their required ABI
// versions are added with the models in stage 4.
func dependencies(ctx context.Context, dir string) []tui.Dependency {
	names := []string{"onnxruntime.dll", "llama.dll", "ffmpeg.exe", "ffprobe.exe"}
	if runtime.GOOS != "windows" {
		names = []string{"libonnxruntime.so", "libllama.so", "ffmpeg", "ffprobe"}
		if runtime.GOOS == "darwin" {
			names[0], names[1] = "libonnxruntime.dylib", "libllama.dylib"
		}
	}
	var out []tui.Dependency
	for i, title := range []string{"ONNX Runtime", "llama.cpp", "ffmpeg"} {
		d := tui.Dependency{Name: title}
		path := filepath.Join(dir, names[i])
		st, err := os.Stat(path)
		if err == nil && !st.Mode().IsRegular() {
			err = errors.New("expected a regular file")
		}
		if err == nil && i < 2 {
			d.Version, err = platform.LibraryVersion(path)
		}
		if err == nil && i == 2 {
			for _, name := range names[2:] {
				timeout, end := context.WithTimeout(ctx, 2*time.Second)
				cmd := exec.CommandContext(timeout, filepath.Join(dir, name), "-version")
				platform.HideWindow(cmd)
				var output []byte
				output, err = cmd.Output()
				end()
				if err != nil {
					break
				}
				line, _, _ := strings.Cut(string(output), "\n")
				fields := strings.Fields(line)
				if len(fields) < 3 || fields[1] != "version" {
					err = errors.New("missing version banner")
					break
				}
				if name == names[2] {
					d.Version = fields[2]
				}
			}
		}
		if err != nil {
			d.State = tui.DepFailed
			d.Detail = err.Error()
			if errors.Is(err, os.ErrNotExist) {
				d.State = tui.DepMissing
			}
		}
		out = append(out, d)
	}
	return out
}
