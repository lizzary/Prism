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

	"prism/internal/engine"
	"prism/internal/platform"
	"prism/internal/tui"
)

func dependencies(ctx context.Context, dir string) []tui.Dependency {
	onnx, onnxErr := engine.ProbeONNX(dir)
	llama, _, llamaErr := engine.ProbeLlama(dir)
	ffmpeg, ffmpegErr := probeFFmpeg(ctx, dir)
	status := func(name, version string, err error) tui.Dependency {
		d := tui.Dependency{Name: name, Version: version}
		if err != nil {
			d.State, d.Detail = tui.DepFailed, err.Error()
			if errors.Is(err, os.ErrNotExist) {
				d.State = tui.DepMissing
			}
		}
		return d
	}
	return []tui.Dependency{status("ONNX Runtime", onnx, onnxErr), status("llama.cpp", llama, llamaErr), status("ffmpeg", ffmpeg, ffmpegErr)}
}

func probeFFmpeg(ctx context.Context, dir string) (string, error) {
	version := ""
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		path := filepath.Join(dir, name)
		if runtime.GOOS == "windows" {
			path += ".exe"
		}
		timeout, end := context.WithTimeout(ctx, 2*time.Second)
		cmd := exec.CommandContext(timeout, path, "-version")
		platform.HideWindow(cmd)
		output, err := cmd.Output()
		end()
		if err != nil {
			return version, err
		}
		line, _, _ := strings.Cut(string(output), "\n")
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[1] != "version" {
			return version, errors.New("missing version banner")
		}
		if name == "ffmpeg" {
			version = fields[2]
		}
	}
	return version, nil
}
