// Package engine owns native inference resources. Model-specific tensor names,
// preprocessing and score interpretation belong to the model drivers.
package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/hybridgroup/yzma/pkg/loader"
	ort "github.com/yalue/onnxruntime_go"
)

var (
	ErrMissing        = errors.New("engineMissing")
	ErrGPUUnavailable = errors.New("gpuUnavailable")
)

// onnxruntime_go v1.31.0 ships the ORT 1.26.0 C API headers.
const ONNXVersion = "1.26.0"

var onnx struct {
	sync.Mutex
	path     string
	sessions int
}

func libraryPath(dir, name string) (string, error) {
	switch runtime.GOOS {
	case "windows":
		name += ".dll"
	case "darwin":
		name = "lib" + name + ".dylib"
	default:
		name = "lib" + name + ".so"
	}
	path, err := filepath.Abs(filepath.Join(dir, name))
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", path)
	}
	return path, nil
}

// ProbeONNX initializes the process-wide environment. Sessions can be closed
// independently while other sessions still use the same native library.
func ProbeONNX(dir string) (string, error) {
	onnx.Lock()
	defer onnx.Unlock()
	return probeONNX(dir)
}

func probeONNX(dir string) (string, error) {
	path, err := libraryPath(dir, "onnxruntime")
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrMissing, err)
	}
	if onnx.path != "" {
		if onnx.path != path {
			return "", fmt.Errorf("%w: ONNX Runtime already initialized from %s", ErrMissing, onnx.path)
		}
		return ONNXVersion, nil
	}
	if runtime.GOOS == "windows" {
		// Open searches alongside onnxruntime.dll for its VC++ runtime. The ORT
		// binding then takes its own LoadLibrary reference to this same DLL.
		lib, err := loader.Open(path)
		if err != nil {
			return "", fmt.Errorf("%w: ONNX Runtime: %w", ErrMissing, err)
		}
		defer lib.Close()
	}
	ort.SetSharedLibraryPath(path)
	if err := ort.InitializeEnvironment(); err != nil {
		return "", fmt.Errorf("%w: require ONNX Runtime %s: %w", ErrMissing, ONNXVersion, err)
	}
	if got := ort.GetVersion(); got != ONNXVersion {
		_ = ort.DestroyEnvironment()
		return "", fmt.Errorf("%w: require ONNX Runtime %s, found %s", ErrMissing, ONNXVersion, got)
	}
	onnx.path = path
	return ONNXVersion, nil
}

type Port struct {
	Name  string
	Shape []int64
	Type  string
}

type Tensor struct {
	Shape   []int64
	Float32 []float32
	Int32   []int32
	Int64   []int64
}

type Session struct {
	mu              sync.Mutex
	session         *ort.DynamicAdvancedSession
	Inputs, Outputs []Port
}

func ports(info []ort.InputOutputInfo) ([]Port, []string, error) {
	if len(info) == 0 {
		return nil, nil, errors.New("model requires at least one input and one output")
	}
	result := make([]Port, len(info))
	names := make([]string, len(info))
	for i, p := range info {
		if p.OrtValueType != ort.ONNXTypeTensor {
			return nil, nil, fmt.Errorf("unsupported port %s (%s)", p.Name, p.OrtValueType)
		}
		var typ string
		switch p.DataType {
		case ort.TensorElementDataTypeFloat:
			typ = "float32"
		case ort.TensorElementDataTypeInt32:
			typ = "int32"
		case ort.TensorElementDataTypeInt64:
			typ = "int64"
		default:
			return nil, nil, fmt.Errorf("unsupported tensor type %s for %s", p.DataType, p.Name)
		}
		result[i] = Port{Name: p.Name, Shape: p.Dimensions, Type: typ}
		names[i] = p.Name
	}
	return result, names, nil
}

func configure(o *ort.SessionOptions, gpu bool, parallelism int) error {
	intra := max(1, parallelism/2)
	if gpu {
		intra = 1
	}
	if err := o.SetIntraOpNumThreads(intra); err != nil {
		return err
	}
	if err := o.SetInterOpNumThreads(1); err != nil {
		return err
	}
	if !gpu {
		return nil
	}
	cuda, err := ort.NewCUDAProviderOptions()
	if err != nil {
		return fmt.Errorf("%w: CUDA: %w", ErrGPUUnavailable, err)
	}
	defer cuda.Destroy()
	if err := o.AppendExecutionProviderCUDA(cuda); err != nil {
		return fmt.Errorf("%w: CUDA: %w", ErrGPUUnavailable, err)
	}
	return nil
}

// OpenONNX opens a CPU session or a CUDA session using the packaged provider.
func OpenONNX(dir, path string, gpu bool, parallelism int, disabledOptimizers ...string) (*Session, error) {
	onnx.Lock()
	defer onnx.Unlock()
	if _, err := probeONNX(dir); err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	o, err := ort.NewSessionOptions()
	if err != nil {
		return nil, err
	}
	defer o.Destroy()
	if err = configure(o, gpu, parallelism); err != nil {
		return nil, err
	}
	if len(disabledOptimizers) > 0 {
		if err = o.AddSessionConfigEntry("optimization.disable_specified_optimizers", strings.Join(disabledOptimizers, ",")); err != nil {
			return nil, err
		}
	}
	inputInfo, outputInfo, err := ort.GetInputOutputInfoWithOptions(path, o)
	if err != nil {
		return nil, sessionError(gpu, err)
	}
	inputs, inNames, err := ports(inputInfo)
	if err != nil {
		return nil, err
	}
	outputs, outNames, err := ports(outputInfo)
	if err != nil {
		return nil, err
	}
	native, err := ort.NewDynamicAdvancedSession(path, inNames, outNames, o)
	if err != nil {
		return nil, sessionError(gpu, err)
	}
	onnx.sessions++
	return &Session{session: native, Inputs: inputs, Outputs: outputs}, nil
}

func sessionError(gpu bool, err error) error {
	// The Go binding exposes ORT session failures as text. Provider library
	// loading and device creation can be deferred until session creation.
	if gpu {
		detail := strings.ToLower(err.Error())
		for _, component := range []string{"cuda", "cudnn", "cublas", "cufft", "execution provider", "executionprovider"} {
			if strings.Contains(detail, component) {
				return fmt.Errorf("%w: CUDA session creation: %w", ErrGPUUnavailable, err)
			}
		}
	}
	return err
}

func (s *Session) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.session == nil {
		return nil
	}
	err := s.session.Destroy()
	s.session = nil
	onnx.Lock()
	onnx.sessions--
	onnx.Unlock()
	return err
}

// Close releases the process-wide environments after the last model closes.
func Close() error {
	onnx.Lock()
	defer onnx.Unlock()
	ggufRuntime.Lock()
	defer ggufRuntime.Unlock()
	if onnx.sessions != 0 || ggufRuntime.models != 0 {
		return fmt.Errorf("cannot close engines with %d ONNX sessions and %d GGUF models", onnx.sessions, ggufRuntime.models)
	}
	closeLlama()
	if onnx.path == "" {
		return nil
	}
	onnx.path = ""
	return ort.DestroyEnvironment()
}

func (t Tensor) value(typ string) (ort.Value, error) {
	shape := ort.Shape(t.Shape)
	if err := shape.Validate(); err != nil {
		return nil, err
	}
	count := shape.FlattenedSize()
	switch typ {
	case "float32":
		if int64(len(t.Float32)) == count {
			return ort.NewTensor(shape, t.Float32)
		}
	case "int32":
		if int64(len(t.Int32)) == count {
			return ort.NewTensor(shape, t.Int32)
		}
	case "int64":
		if int64(len(t.Int64)) == count {
			return ort.NewTensor(shape, t.Int64)
		}
	}
	return nil, fmt.Errorf("expected %d elements of type %s", count, typ)
}

func destroy(values []ort.Value) {
	for _, v := range values {
		if v != nil {
			_ = v.Destroy()
		}
	}
}

func (s *Session) Run(ctx context.Context, inputs []Tensor) ([]Tensor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.session == nil {
		return nil, errors.New("ONNX session is closed")
	}
	if len(inputs) != len(s.Inputs) {
		return nil, fmt.Errorf("expected %d inputs, received %d", len(s.Inputs), len(inputs))
	}
	values := make([]ort.Value, len(inputs))
	defer destroy(values)
	for i, t := range inputs {
		v, err := t.value(s.Inputs[i].Type)
		if err != nil {
			return nil, fmt.Errorf("input %s: %w", s.Inputs[i].Name, err)
		}
		values[i] = v
	}
	opts, err := ort.NewRunOptions()
	if err != nil {
		return nil, err
	}
	defer opts.Destroy()
	terminated := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = opts.Terminate()
		close(terminated)
	})
	out := make([]ort.Value, len(s.Outputs))
	defer destroy(out)
	err = s.session.RunWithOptions(values, out, opts)
	if !stop() {
		<-terminated
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	result := make([]Tensor, len(out))
	for i, v := range out {
		t := Tensor{Shape: v.GetShape()}
		// The binding copies native outputs into Go-managed slices before
		// returning. Releasing the OrtValue does not invalidate those slices.
		switch v := v.(type) {
		case *ort.Tensor[float32]:
			t.Float32 = v.GetData()
		case *ort.Tensor[int32]:
			t.Int32 = v.GetData()
		case *ort.Tensor[int64]:
			t.Int64 = v.GetData()
		default:
			return nil, fmt.Errorf("unsupported output %s (%T)", s.Outputs[i].Name, v)
		}
		result[i] = t
	}
	return result, nil
}
