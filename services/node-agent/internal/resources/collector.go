package resources

import (
	"context"
	"errors"
	"math"
	"time"
)

// Collect reads real, host-local resource measurements. Platform files provide
// the implementation so unsupported metrics are never replaced with estimates.
func Collect(ctx context.Context) (Snapshot, error) {
	if ctx == nil {
		return Snapshot{}, errors.New("resource collection requires a context")
	}
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	snapshot, err := collectPlatform(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	snapshot.CollectedAtUTC = time.Now().UTC()
	return snapshot, nil
}

func percentage(used, total uint64) float64 {
	if total == 0 || used == 0 {
		return 0
	}
	value := (float64(used) / float64(total)) * 100
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0
	}
	return math.Round(value*10) / 10
}
