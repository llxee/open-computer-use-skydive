//go:build !windows

package runtimeadapters

import (
	"context"
	"net"
)

func dialNamedPipe(_ context.Context, _ string) (net.Conn, error) {
	return nil, errNamedPipeUnsupported
}
