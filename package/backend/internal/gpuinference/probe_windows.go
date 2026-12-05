package gpuinference

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Only the system directory and absolute PATH entries are also reliably
// visible to a freshly launched inference worker. Ignore relative entries.
func findLibrary(name string, dirs []string) (string, error) {
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			continue
		}
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path, nil
		}
	}
	return "", fmt.Errorf("%s missing from Windows system directory and PATH", name)
}

type probeLibraries struct {
	dirs    []string
	handles []*windows.DLL
}

func (p *probeLibraries) load(name string, dirs []string) (*windows.DLL, error) {
	path, err := findLibrary(name, dirs)
	if err != nil {
		return nil, err
	}
	h, err := windows.LoadLibraryEx(path, 0, windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return nil, fmt.Errorf("load %s: %w", path, err)
	}
	dll := &windows.DLL{Name: name, Handle: h}
	p.handles = append(p.handles, dll)
	return dll, nil
}

func (p *probeLibraries) close() {
	for i := len(p.handles) - 1; i >= 0; i-- {
		_ = p.handles[i].Release()
	}
}

//go:uintptrescapes
func nativeCall(dll *windows.DLL, name string, args ...uintptr) error {
	proc, err := dll.FindProc(name)
	if err != nil {
		return err
	}
	status, _, _ := proc.Call(args...)
	if int32(status) != 0 {
		return fmt.Errorf("%s returned status %d", name, int32(status))
	}
	return nil
}

// The cuDNN 9 DLL has the same basename for CUDA 12 and 13. Ask the
// actual library which toolkit it was compiled with before choosing ORT.
func (p *probeLibraries) toolkit(driverVersion int32) (int, *windows.DLL, error) {
	dnn, err := p.load("cudnn64_9.dll", p.dirs)
	if err != nil {
		return 0, nil, err
	}
	version, err := dnn.FindProc("cudnnGetCudartVersion")
	if err != nil {
		return 0, nil, err
	}
	builtWith, _, _ := version.Call()
	cuda := int(builtWith) / 1000
	var names []string
	switch cuda {
	case 12:
		if driverVersion < 12000 {
			return 0, nil, fmt.Errorf("CUDA 12 driver required (found %d)", driverVersion)
		}
		cudart, err := p.load("cudart64_12.dll", p.dirs)
		if err != nil {
			return 0, nil, err
		}
		var rt int32
		if err = nativeCall(cudart, "cudaRuntimeGetVersion", uintptr(unsafe.Pointer(&rt))); err != nil {
			return 0, nil, err
		}
		if rt < 12080 || rt >= 13000 {
			return 0, nil, fmt.Errorf("CUDA runtime 12.8 or later 12.x required (found %d)", rt)
		}
		names = []string{"cublasLt64_12.dll", "cublas64_12.dll", "cufft64_11.dll"}
	case 13:
		if driverVersion < 13000 {
			return 0, nil, fmt.Errorf("CUDA 13 driver required (found %d)", driverVersion)
		}
		names = []string{"cublasLt64_13.dll", "cublas64_13.dll", "cufft64_12.dll"}
	default:
		return 0, nil, fmt.Errorf("unsupported cuDNN toolkit version %d", builtWith)
	}
	// cuDNN loads these DLLs on demand. Its small entry-point DLL alone
	// can report a version on a machine where a convolution cannot run.
	names = append(names, "cudnn_graph64_9.dll", "cudnn_ops64_9.dll",
		"cudnn_heuristic64_9.dll", "cudnn_engines_precompiled64_9.dll",
		"cudnn_engines_runtime_compiled64_9.dll", "cudnn_cnn64_9.dll")
	for _, name := range names {
		if _, err := p.load(name, p.dirs); err != nil {
			return 0, nil, err
		}
	}
	return cuda, dnn, nil
}

// These are the CUDA kernels in the pinned Windows ORT providers (cuobjdump
// -lelf/-lptx). Within a major, an ordinary cubin runs on later minors.
// Architecture-specific 'a' binaries require an exact compute capability.
func supportsCompute(cuda int, major, minor, driverVersion int32) bool {
	if cuda == 12 {
		// 1.26 includes sm75, sm86, sm89 and compute90 PTX (CUDA 12.8).
		return (major == 7 && minor >= 5) || (major == 8 && minor >= 6) ||
			(major >= 9 && driverVersion >= 12080)
	}
	// 1.27 includes sm75/80/86/89, sm90a/100a/120a and compute120 PTX.
	return cuda == 13 && ((major == 7 && minor >= 5) || major == 8 ||
		(major == 9 && minor == 0) || (major == 10 && minor == 0) || major >= 12)
}

func probeDevice(driver, dnn *windows.DLL, ordinal, cuda int, driverVersion int32) (Device, error) {
	var dev, major, minor int32
	if err := nativeCall(driver, "cuDeviceGet", uintptr(unsafe.Pointer(&dev)), uintptr(ordinal)); err != nil {
		return Device{}, err
	}
	if err := nativeCall(driver, "cuDeviceGetAttribute", uintptr(unsafe.Pointer(&major)), 75, uintptr(dev)); err != nil {
		return Device{}, err
	}
	if err := nativeCall(driver, "cuDeviceGetAttribute", uintptr(unsafe.Pointer(&minor)), 76, uintptr(dev)); err != nil {
		return Device{}, err
	}
	if !supportsCompute(cuda, major, minor, driverVersion) {
		return Device{}, fmt.Errorf("CUDA %d provider does not support SM %d.%d with driver %d", cuda, major, minor, driverVersion)
	}
	var uuid [16]byte
	if err := nativeCall(driver, "cuDeviceGetUuid_v2", uintptr(unsafe.Pointer(&uuid)), uintptr(dev)); err != nil {
		return Device{}, err
	}
	var name [256]byte
	if err := nativeCall(driver, "cuDeviceGetName", uintptr(unsafe.Pointer(&name)), uintptr(len(name)), uintptr(dev)); err != nil {
		return Device{}, err
	}

	// CUDA's current context is thread-local. Exercise cuDNN in the
	// selected device's context and release both before moving to the next.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var gpuCtx, handle uintptr
	if err := nativeCall(driver, "cuCtxCreate_v2", uintptr(unsafe.Pointer(&gpuCtx)), 0, uintptr(dev)); err != nil {
		return Device{}, err
	}
	defer nativeCall(driver, "cuCtxDestroy_v2", gpuCtx)
	if err := nativeCall(dnn, "cudnnCreate", uintptr(unsafe.Pointer(&handle))); err != nil {
		return Device{}, err
	}
	if err := nativeCall(dnn, "cudnnDestroy", handle); err != nil {
		return Device{}, err
	}

	id := fmt.Sprintf("GPU-%x-%x-%x-%x-%x", uuid[:4], uuid[4:6], uuid[6:8], uuid[8:10], uuid[10:])
	return Device{ID: id, Name: string(bytes.TrimRight(name[:], "\x00")), Ordinal: ordinal, CUDA: cuda}, nil
}

// ProbeLocal runs only in --probe-nvidia. Each failure is scoped to its
// device so one inaccessible adapter does not hide usable adapters.
func ProbeLocal(ctx context.Context) ([]Device, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	p := probeLibraries{dirs: append([]string{system}, filepath.SplitList(os.Getenv("PATH"))...)}
	defer p.close()
	driver, err := p.load("nvcuda.dll", []string{system})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrIncompatibleEnvironment, err)
	}
	if err = nativeCall(driver, "cuInit", 0); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrIncompatibleEnvironment, err)
	}
	var count, driverVersion int32
	if err = nativeCall(driver, "cuDeviceGetCount", uintptr(unsafe.Pointer(&count))); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrIncompatibleEnvironment, err)
	}
	if count == 0 {
		return []Device{}, nil
	}
	if err = nativeCall(driver, "cuDriverGetVersion", uintptr(unsafe.Pointer(&driverVersion))); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrIncompatibleEnvironment, err)
	}
	cuda, dnn, err := p.toolkit(driverVersion)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrIncompatibleEnvironment, err)
	}
	var devices []Device
	var failures []error
	for i := range int(count) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		device, err := probeDevice(driver, dnn, i, cuda, driverVersion)
		if err != nil {
			failures = append(failures, fmt.Errorf("CUDA device %d: %w", i, err))
			continue
		}
		devices = append(devices, device)
	}
	if len(devices) == 0 {
		return nil, fmt.Errorf("%w: %w", ErrIncompatibleEnvironment, errors.Join(failures...))
	}
	return devices, nil
}
