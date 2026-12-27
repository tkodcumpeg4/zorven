//go:build !linux && !windows && !darwin

package specs

import (
	"context"

	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

func collectOS(context.Context, *protocol.DeviceSpecs) {}
