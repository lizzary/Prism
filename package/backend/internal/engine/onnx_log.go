package engine

// #include "onnx_log.h"
import "C"

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"

	"github.com/hybridgroup/yzma/pkg/loader"
	ort "github.com/yalue/onnxruntime_go"
)

var onnxLogger atomic.Pointer[slog.Logger]

// SetONNXLogger sets the destination for logs from native runtime threads.
func SetONNXLogger(logger *slog.Logger) {
	if logger != nil {
		logger = logger.With("module", "onnxruntime")
	}
	onnxLogger.Store(logger)
}

//export prismONNXLog
func prismONNXLog(severity C.int, category, id, location, message *C.char) {
	logger := onnxLogger.Load()
	if logger == nil {
		return
	}
	level := slog.LevelError // ORT ERROR and FATAL
	switch severity {
	case C.ORT_LOGGING_LEVEL_VERBOSE:
		level = slog.LevelDebug
	case C.ORT_LOGGING_LEVEL_INFO:
		level = slog.LevelInfo
	case C.ORT_LOGGING_LEVEL_WARNING:
		level = slog.LevelWarn
	}
	logger.Log(context.Background(), level, C.GoString(message),
		"category", C.GoString(category), "log_id", C.GoString(id), "location", C.GoString(location))
}

func initONNXEnvironment(path string, gpu bool) (string, error) {
	// On Windows, load the VC++ runtime from alongside onnxruntime.dll.
	lib, err := loader.Open(path)
	if err != nil {
		return "", err
	}
	defer lib.Close()
	symbol, err := lib.Get("OrtGetApiBase")
	if err != nil {
		return "", err
	}
	var version *C.char
	api := C.prismLogAPI(C.uintptr_t(symbol), &version)
	got := C.GoString(version)
	if got != ONNXVersion && !(gpu && got == "1.27.0") {
		return "", fmt.Errorf("unsupported ONNX Runtime version %s", got)
	}
	if api == nil {
		return "", errors.New("ONNX Runtime C API unavailable")
	}

	// ORT shares the first environment across callers. Register our callback
	// before the Go binding takes its own environment and library references.
	var env *C.OrtEnv
	var status *C.OrtStatus
	message := C.prismCreateLogEnv(api, &env, &status)
	defer C.prismReleaseLogEnv(api, env, status)
	if status != nil {
		return "", errors.New(C.GoString(message))
	}
	ort.SetSharedLibraryPath(path)
	return got, ort.InitializeEnvironment()
}
