//go:build models

package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Use the DLL and example_dynamic_axes.onnx shipped in onnxruntime_go's
// test_data directory to exercise the real native API with a known graph.
func TestNativeORT(t *testing.T) {
	dir := os.Getenv("PRISM_TEST_ORT_FIXTURES")
	if dir == "" {
		t.Skip("set PRISM_TEST_ORT_FIXTURES to the binding's test_data directory")
	}
	defer func() {
		if err := Close(); err != nil {
			t.Error(err)
		}
	}()
	path := filepath.Join(dir, "example_dynamic_axes.onnx")
	s, err := OpenONNX(dir, path, false, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := Close(); err == nil {
		t.Fatal("engine closed while a session was live")
	}
	x := make([]float32, 20)
	for i := range x {
		x[i] = float32(i)
	}
	got, err := s.Run(t.Context(), []Tensor{{Shape: []int64{2, 10}, Float32: x}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !slices.Equal(got[0].Float32, []float32{45, 145}) || !slices.Equal(got[0].Shape, []int64{2}) {
		t.Fatalf("unexpected outputs: %+v", got)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = s.Run(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled run: %v", err)
	}
	// The upstream fixture is a CPU-only release.
	extra, err := OpenONNX(dir, path, true, 4)
	if err == nil {
		extra.Close()
		t.Fatal("GPU request unexpectedly succeeded with CPU-only runtime")
	}
	if !errors.Is(err, ErrGPUUnavailable) {
		t.Fatalf("GPU failure: %v", err)
	}
}

func TestNativeGGUF(t *testing.T) {
	dir := os.Getenv("PRISM_TEST_LLAMA")
	if dir == "" {
		t.Skip("set PRISM_TEST_LLAMA to the native llama.cpp directory")
	}
	defer func() {
		if err := Close(); err != nil {
			t.Error(err)
		}
	}()
	version, devices, err := ProbeLlama(dir)
	if err != nil || version == "" || len(devices) == 0 {
		t.Fatalf("version=%q devices=%v err=%v", version, devices, err)
	}
	t.Logf("llama.cpp %s devices %v", version, devices)
	if path := os.Getenv("PRISM_TEST_GGUF"); path != "" {
		model, err := OpenGGUF(dir, path)
		if err != nil {
			t.Fatal(err)
		}
		if err = model.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNativeCUDA(t *testing.T) {
	dir := os.Getenv("PRISM_TEST_ORT_CUDA")
	fixtures := os.Getenv("PRISM_TEST_ORT_FIXTURES")
	if dir == "" || fixtures == "" {
		t.Skip("set PRISM_TEST_ORT_CUDA and PRISM_TEST_ORT_FIXTURES for a CUDA host")
	}
	defer func() {
		if err := Close(); err != nil {
			t.Error(err)
		}
	}()
	s, err := OpenONNX(dir, filepath.Join(fixtures, "example_dynamic_axes.onnx"), true, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	x := []float32{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	got, err := s.Run(t.Context(), []Tensor{{Shape: []int64{1, 10}, Float32: x}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !slices.Equal(got[0].Float32, []float32{55}) {
		t.Fatalf("CUDA outputs: %+v", got)
	}
}
