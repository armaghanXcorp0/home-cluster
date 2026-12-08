//go:build !linux && !windows

package resources

import (
	"context"
	"errors"
)

func collectPlatform(context.Context) (Snapshot, error) {
	return Snapshot{}, errors.New("resource telemetry is currently supported on Linux and Windows only")
}
