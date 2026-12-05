package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"prism/internal/gpuinference"
)

// runGPUProbe prints the check's report. A missing driver, library or usable
// adapter is a completed check; only a probe that cannot run exits nonzero.
func runGPUProbe() int {
	report, err := gpuinference.ProbeLocal(context.Background())
	if err == nil {
		err = json.NewEncoder(os.Stdout).Encode(report)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
