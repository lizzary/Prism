package engine

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/hybridgroup/yzma/pkg/llama"
)

var ggufRuntime struct {
	sync.Mutex
	path    string
	version string
	devices []string
	models  int
}

// yzma v1.35.0 pins the v1.1.1 native release. Its Windows binary reports
// "1.1.1-dev". Verify this before using any version-sensitive C structs.
const LlamaVersion = "1.1.1"

// ProbeLlama binds the symbols required by yzma and enumerates the backends
// shipped alongside the native library. All GGUF models share this runtime.
func ProbeLlama(dir string) (string, []string, error) {
	ggufRuntime.Lock()
	defer ggufRuntime.Unlock()
	return probeLlama(dir)
}

func probeLlama(dir string) (string, []string, error) {
	path, err := libraryPath(dir, "llama")
	if err != nil {
		return "", nil, fmt.Errorf("%w: %w", ErrMissing, err)
	}
	if ggufRuntime.path != "" {
		if ggufRuntime.path != path {
			return "", nil, fmt.Errorf("%w: llama.cpp already initialized from %s", ErrMissing, ggufRuntime.path)
		}
		if ggufRuntime.version != "" {
			return ggufRuntime.version, slices.Clone(ggufRuntime.devices), nil
		}
	} else if err := llama.Load(filepath.Dir(path)); err != nil {
		return "", nil, fmt.Errorf("%w: llama.cpp: %w", ErrMissing, err)
	}
	version := llama.Version()
	if strings.TrimSuffix(version, "-dev") != LlamaVersion {
		return "", nil, fmt.Errorf("%w: require llama.cpp %s, found %q", ErrMissing, LlamaVersion, version)
	}
	// Native progress messages would overwrite the interactive terminal.
	llama.LogSet(llama.LogSilent())
	if err := llama.Init(); err != nil {
		return "", nil, fmt.Errorf("%w: llama.cpp: %w", ErrMissing, err)
	}
	var devices []string
	for i := range llama.GGMLBackendDeviceCount() {
		dev := llama.GGMLBackendDeviceGet(i)
		if dev != 0 {
			devices = append(devices, strings.TrimSpace(llama.GGMLBackendDeviceDescription(dev)))
		}
	}
	ggufRuntime.path = path
	ggufRuntime.version = version
	ggufRuntime.devices = devices
	return version, slices.Clone(devices), nil
}

type GGUFModel struct {
	mu     sync.Mutex
	handle llama.Model
}

func OpenGGUF(dir, path string) (*GGUFModel, error) {
	ggufRuntime.Lock()
	defer ggufRuntime.Unlock()
	if _, _, err := probeLlama(dir); err != nil {
		return nil, err
	}
	handle, err := llama.ModelLoadFromFile(path, llama.ModelDefaultParams())
	if err != nil {
		return nil, err
	}
	ggufRuntime.models++
	return &GGUFModel{handle: handle}, nil
}

func (m *GGUFModel) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.handle == 0 {
		return nil
	}
	err := llama.ModelFree(m.handle)
	m.handle = 0
	ggufRuntime.Lock()
	ggufRuntime.models--
	ggufRuntime.Unlock()
	return err
}

// yzma retains the symbol bindings but frees the backend and unregisters
// devices in Close. A later Init can reuse the same bindings.
func closeLlama() {
	if ggufRuntime.version != "" {
		llama.Close()
		ggufRuntime.version = ""
		ggufRuntime.devices = nil
	}
}
