package engine

import (
	"context"
	_ "embed"
	"fmt"

	ort "github.com/yalue/onnxruntime_go"
)

// A single Conv with two [1,1,2,2] float inputs and a [1,1,1,1] output.
// Both inputs come from the caller, preventing constant folding.
//
//go:embed probe_conv.onnx
var probeConv []byte

// VerifyGPUAt exercises a staged distribution on the selected device before
// the installer publishes it. The caller can move the directory on return.
func VerifyGPUAt(ctx context.Context, gpuStageDir string, ordinal int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if ordinal < 0 {
		return fmt.Errorf("%w: invalid CUDA device ordinal %d", ErrGPUUnavailable, ordinal)
	}
	worker := gpuSession{model: gpuModel{Directory: gpuStageDir, Device: ordinal}}
	if _, err := worker.start(ctx); err != nil {
		return err
	}
	return worker.close()
}

func verifyGPUModel(model gpuModel) error {
	if _, err := probeONNX(model.Directory, true); err != nil {
		return err
	}
	defer Close()
	options, err := ort.NewSessionOptions()
	if err != nil {
		return err
	}
	defer options.Destroy()
	if err := configure(options, model.Device, 1); err != nil {
		return err
	}
	if err := options.AddSessionConfigEntry("session.disable_cpu_ep_fallback", "1"); err != nil {
		return err
	}
	data, err := ort.NewTensor(ort.NewShape(1, 1, 2, 2), []float32{1, 2, 3, 4})
	if err != nil {
		return err
	}
	defer data.Destroy()
	result, err := ort.NewEmptyTensor[float32](ort.NewShape(1, 1, 1, 1))
	if err != nil {
		return err
	}
	defer result.Destroy()
	session, err := ort.NewAdvancedSessionWithONNXData(probeConv, []string{"X", "W"}, []string{"Y"}, []ort.Value{data, data}, []ort.Value{result}, options)
	if err != nil {
		return err
	}
	defer session.Destroy()
	if err := session.Run(); err != nil {
		return err
	}
	if got := result.GetData()[0]; got != 30 {
		return fmt.Errorf("CUDA convolution returned %g, expected 30", got)
	}
	return nil
}
