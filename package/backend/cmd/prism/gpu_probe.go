package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"prism/internal/gpuinference"
)

func runGPUProbe() int {
	devices, err := gpuinference.ProbeLocal(context.Background())
	if errors.Is(err, gpuinference.ErrIncompatibleEnvironment) {
		fmt.Fprintln(os.Stderr, err)
		devices, err = []gpuinference.Device{}, nil
	}
	if err == nil {
		err = json.NewEncoder(os.Stdout).Encode(devices)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
