//go:build !windows

package gpuinference

import "context"

func ProbeLocal(ctx context.Context) (Report, error) {
	report := emptyReport()
	report.Problem = "platform"
	return report, ctx.Err()
}
