package runtimeadapters

import "errors"

var errNamedPipeUnsupported = errors.New("runtime pipe: Windows named pipes are not supported on this platform")
