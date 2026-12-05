//go:build !windows

package gpuinference

import "context"

func ProbeLocal(ctx context.Context) ([]Device, error) {
	return []Device{}, ctx.Err()
}
