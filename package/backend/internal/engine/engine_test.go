package engine

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestMissingLibraries(t *testing.T) {
	dir := t.TempDir()
	_, err := ProbeONNX(dir)
	if !errors.Is(err, ErrMissing) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ONNX: %v", err)
	}
	_, _, err = ProbeLlama(dir)
	if !errors.Is(err, ErrMissing) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("llama: %v", err)
	}
}

func TestInvalidLibraries(t *testing.T) {
	dir := t.TempDir()
	names := []string{"libonnxruntime.so", "libggml.so", "libllama.so"}
	switch runtime.GOOS {
	case "windows":
		names = []string{"onnxruntime.dll", "ggml.dll", "llama.dll"}
	case "darwin":
		names = []string{"libonnxruntime.dylib", "libggml.dylib", "libllama.dylib"}
	}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("not a shared library"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ProbeONNX(dir); !errors.Is(err, ErrMissing) {
		t.Fatalf("ONNX: %v", err)
	}
	if _, _, err := ProbeLlama(dir); !errors.Is(err, ErrMissing) {
		t.Fatalf("llama: %v", err)
	}
}

func TestProviderFailureClassification(t *testing.T) {
	if err := sessionError(true, errors.New("invalid protobuf")); errors.Is(err, ErrGPUUnavailable) {
		t.Fatal(err)
	}
	if err := sessionError(true, errors.New("CUDA failure 100: no device")); !errors.Is(err, ErrGPUUnavailable) {
		t.Fatal(err)
	}
}
