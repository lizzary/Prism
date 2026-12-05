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

// probeError is a completed negative check, classified as in Report.Problem.
type probeError struct {
	code string
	err  error
}

func (e *probeError) Error() string { return e.err.Error() }
func (e *probeError) Unwrap() error { return e.err }

func classify(code string, err error) error { return &probeError{code, err} }

// The CUDA math libraries the pinned ORT CUDA providers load, by CUDA major.
// CUDA 12 also needs its runtime at 12.8 or later (checked in toolkit).
var cudaLibraries = map[int][]string{
	12: {"cublasLt64_12.dll", "cublas64_12.dll", "cufft64_11.dll"},
	13: {"cublasLt64_13.dll", "cublas64_13.dll", "cufft64_12.dll"},
}

// surveyCUDA lists the CUDA majors whose libraries are all on the search path.
// It only looks for the files, so a check that stops at a missing cuDNN can
// still say whether CUDA is there.
func surveyCUDA(dirs []string) []int {
	found := []int{}
	for _, major := range []int{12, 13} {
		names := cudaLibraries[major]
		if major == 12 {
			names = append([]string{"cudart64_12.dll"}, names...)
		}
		complete := true
		for _, name := range names {
			if _, err := findLibrary(name, dirs); err != nil {
				complete = false
				break
			}
		}
		if complete {
			found = append(found, major)
		}
	}
	return found
}

// The cuDNN 9 DLL has the same basename for CUDA 12 and 13. Ask the
// actual library which toolkit it was compiled with before choosing ORT.
// The CUDA major is returned as soon as cuDNN reports it, also with an error.
func (p *probeLibraries) toolkit(driverVersion int32) (int, *windows.DLL, error) {
	dnn, err := p.load("cudnn64_9.dll", p.dirs)
	if err != nil {
		return 0, nil, classify("cudnn", err)
	}
	version, err := dnn.FindProc("cudnnGetCudartVersion")
	if err != nil {
		return 0, nil, classify("cudnn", err)
	}
	builtWith, _, _ := version.Call()
	cuda := int(builtWith) / 1000
	switch cuda {
	case 12:
		if driverVersion < 12000 {
			return cuda, nil, classify("driverOld", fmt.Errorf("CUDA 12 driver required (found %d)", driverVersion))
		}
		cudart, err := p.load("cudart64_12.dll", p.dirs)
		if err != nil {
			return cuda, nil, classify("cuda", err)
		}
		var rt int32
		if err = nativeCall(cudart, "cudaRuntimeGetVersion", uintptr(unsafe.Pointer(&rt))); err != nil {
			return cuda, nil, classify("cuda", err)
		}
		if rt < 12080 || rt >= 13000 {
			return cuda, nil, classify("cudaOld", fmt.Errorf("CUDA runtime 12.8 or later 12.x required (found %d)", rt))
		}
	case 13:
		if driverVersion < 13000 {
			return cuda, nil, classify("driverOld", fmt.Errorf("CUDA 13 driver required (found %d)", driverVersion))
		}
	default:
		return cuda, nil, classify("toolkit", fmt.Errorf("unsupported cuDNN toolkit version %d", builtWith))
	}
	for _, name := range cudaLibraries[cuda] {
		if _, err := p.load(name, p.dirs); err != nil {
			return cuda, nil, classify("cuda", err)
		}
	}
	// cuDNN loads these DLLs on demand. Its small entry-point DLL alone
	// can report a version on a machine where a convolution cannot run.
	for _, name := range []string{"cudnn_graph64_9.dll", "cudnn_ops64_9.dll",
		"cudnn_heuristic64_9.dll", "cudnn_engines_precompiled64_9.dll",
		"cudnn_engines_runtime_compiled64_9.dll", "cudnn_cnn64_9.dll"} {
		if _, err := p.load(name, p.dirs); err != nil {
			return cuda, nil, classify("cudnn", err)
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

// cudaDevice is an adapter described by the driver API alone. Describing it
// needs no context, so the check can name adapters a missing library or an
// unsupported architecture keeps from being used.
type cudaDevice struct {
	handle, major, minor int32
	device               Device
}

func describeDevice(driver *windows.DLL, ordinal int) (cudaDevice, error) {
	d := cudaDevice{device: Device{Ordinal: ordinal}}
	if err := nativeCall(driver, "cuDeviceGet", uintptr(unsafe.Pointer(&d.handle)), uintptr(ordinal)); err != nil {
		return d, err
	}
	var name [256]byte
	if err := nativeCall(driver, "cuDeviceGetName", uintptr(unsafe.Pointer(&name)), uintptr(len(name)), uintptr(d.handle)); err != nil {
		return d, err
	}
	if end := bytes.IndexByte(name[:], 0); end >= 0 {
		d.device.Name = string(name[:end])
	} else {
		d.device.Name = string(name[:])
	}
	if err := nativeCall(driver, "cuDeviceGetAttribute", uintptr(unsafe.Pointer(&d.major)), 75, uintptr(d.handle)); err != nil {
		return d, err
	}
	if err := nativeCall(driver, "cuDeviceGetAttribute", uintptr(unsafe.Pointer(&d.minor)), 76, uintptr(d.handle)); err != nil {
		return d, err
	}
	d.device.Compute = fmt.Sprintf("%d.%d", d.major, d.minor)
	// The memory size only helps the user choose an adapter; it never decides usability.
	var memory uint64
	if nativeCall(driver, "cuDeviceTotalMem_v2", uintptr(unsafe.Pointer(&memory)), uintptr(d.handle)) == nil {
		d.device.Memory = int64(memory)
	}
	return d, nil
}

// The UUID identifies the adapter across reordering, so a selection made now
// still names the same card when the CUDA ordinals change.
func deviceUUID(driver *windows.DLL, handle int32) (string, error) {
	var uuid [16]byte
	if err := nativeCall(driver, "cuDeviceGetUuid_v2", uintptr(unsafe.Pointer(&uuid)), uintptr(handle)); err != nil {
		return "", err
	}
	return fmt.Sprintf("GPU-%x-%x-%x-%x-%x", uuid[:4], uuid[4:6], uuid[6:8], uuid[8:10], uuid[10:]), nil
}

// CUDA's current context is thread-local. Exercise cuDNN in the selected
// device's context and release both before moving to the next.
func exerciseDevice(driver, dnn *windows.DLL, handle int32) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var gpuCtx, dnnHandle uintptr
	if err := nativeCall(driver, "cuCtxCreate_v2", uintptr(unsafe.Pointer(&gpuCtx)), 0, uintptr(handle)); err != nil {
		return err
	}
	defer nativeCall(driver, "cuCtxDestroy_v2", gpuCtx)
	if err := nativeCall(dnn, "cudnnCreate", uintptr(unsafe.Pointer(&dnnHandle))); err != nil {
		return err
	}
	return nativeCall(dnn, "cudnnDestroy", dnnHandle)
}

// ProbeLocal runs only in --probe-nvidia. Each failure is scoped to its
// device so one inaccessible adapter does not hide usable adapters. A missing
// driver or library completes the check with a Problem rather than an error.
func ProbeLocal(ctx context.Context) (Report, error) {
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return Report{}, err
	}
	report := emptyReport()
	unusable := func(code string, err error) (Report, error) {
		report.Problem, report.Detail = code, err.Error()
		return report, nil
	}
	p := probeLibraries{dirs: append([]string{system}, filepath.SplitList(os.Getenv("PATH"))...)}
	defer p.close()
	driver, err := p.load("nvcuda.dll", []string{system})
	if err != nil {
		return unusable("driver", err)
	}
	if err = nativeCall(driver, "cuInit", 0); err != nil {
		return unusable("driver", err)
	}
	var count, driverVersion int32
	if err = nativeCall(driver, "cuDeviceGetCount", uintptr(unsafe.Pointer(&count))); err != nil {
		return unusable("driver", err)
	}
	if count == 0 {
		return unusable("devices", errors.New("the NVIDIA driver reports no CUDA devices"))
	}
	if err = nativeCall(driver, "cuDriverGetVersion", uintptr(unsafe.Pointer(&driverVersion))); err != nil {
		return unusable("driver", err)
	}
	report.Environment.Driver = fmt.Sprintf("%d.%d", driverVersion/1000, driverVersion%1000/10)
	report.Environment.CUDA = surveyCUDA(p.dirs)
	var failures []error
	reject := func(d Device, code string, err error) {
		report.Rejected = append(report.Rejected, Rejected{
			Ordinal: d.Ordinal, Name: d.Name, Compute: d.Compute, Memory: d.Memory, Problem: code, Detail: err.Error(),
		})
		failures = append(failures, fmt.Errorf("CUDA device %d: %w", d.Ordinal, err))
	}
	var found []cudaDevice
	for i := range int(count) {
		if err := ctx.Err(); err != nil {
			return Report{}, err
		}
		d, err := describeDevice(driver, i)
		if err != nil {
			reject(d.device, "device", err)
			continue
		}
		found = append(found, d)
	}
	cuda, dnn, err := p.toolkit(driverVersion)
	report.Environment.CuDNN = cuda
	if err != nil {
		code := "cudnn"
		var classified *probeError
		if errors.As(err, &classified) {
			code = classified.code
		}
		for _, d := range found {
			reject(d.device, code, err)
		}
		return unusable(code, err)
	}
	for _, d := range found {
		if err := ctx.Err(); err != nil {
			return Report{}, err
		}
		d.device.CUDA = cuda
		if !supportsCompute(cuda, d.major, d.minor, driverVersion) {
			reject(d.device, "compute", fmt.Errorf("CUDA %d provider does not support SM %d.%d with driver %d", cuda, d.major, d.minor, driverVersion))
			continue
		}
		id, err := deviceUUID(driver, d.handle)
		if err == nil {
			err = exerciseDevice(driver, dnn, d.handle)
		}
		if err != nil {
			reject(d.device, "device", err)
			continue
		}
		d.device.ID = id
		report.Devices = append(report.Devices, d.device)
	}
	if len(report.Devices) == 0 {
		return unusable(commonProblem(report.Rejected), errors.Join(failures...))
	}
	return report, nil
}
