package helperipc

const (
	// CodeHelperUnavailable indicates the helper process is missing, exited,
	// disconnected, or did not answer in time. It is the only generic retryable
	// transport/availability failure code.
	CodeHelperUnavailable = "helper/unavailable"
	// CodeHelperVersionMismatch indicates the helper reported an incompatible
	// protocol or API version.
	CodeHelperVersionMismatch = "helper/version_mismatch"
	// CodeHelperUnsupported is returned by a helper for an unknown command.
	CodeHelperUnsupported = "helper/unsupported_command"
	// CodeHelperProtocolError indicates a framing, sequence, JSON, or media
	// sample protocol violation. The helper connection is closed when this
	// happens.
	CodeHelperProtocolError = "helper/protocol_error"
	// CodeHelperUnresponsive is reserved for watchdog/heartbeat callers that
	// decide a live helper stopped answering.
	CodeHelperUnresponsive = "helper/unresponsive"
)

// HelperError is the error type returned by the helper IPC client. It never
// carries the IPC token in Message or Details; callers must likewise keep
// tokens out of logs and diagnostics.
type HelperError struct {
	OcuCode   string
	Message   string
	Retryable bool
	Details   map[string]any
}

func (e *HelperError) Error() string {
	if e == nil {
		return "helperipc: helper error"
	}
	if e.OcuCode != "" {
		if e.Message != "" {
			return e.OcuCode + ": " + e.Message
		}
		return e.OcuCode
	}
	if e.Message != "" {
		return e.Message
	}
	return "helperipc: helper error"
}

func cloneHelperError(e *HelperError) *HelperError {
	if e == nil {
		return nil
	}
	return &HelperError{
		OcuCode:   e.OcuCode,
		Message:   e.Message,
		Retryable: e.Retryable,
		Details:   cloneStringMap(e.Details),
	}
}

func helperErrorFromRPC(rpcErr *RPCError) *HelperError {
	if rpcErr == nil {
		return newHelperUnavailable("helper returned an empty error")
	}
	code := rpcErr.OcuCode
	if code == "" {
		code = CodeHelperProtocolError
	}
	message := rpcErr.Message
	if message == "" {
		message = "helper request failed"
	}
	return &HelperError{
		OcuCode:   code,
		Message:   message,
		Retryable: retryableForCode(code),
		Details:   cloneStringMap(rpcErr.Details),
	}
}

func retryableForCode(code string) bool {
	switch code {
	case CodeHelperUnavailable, CodeHelperUnresponsive:
		return true
	default:
		return false
	}
}

func newHelperError(code, message string, retryable bool, details map[string]any) *HelperError {
	return &HelperError{
		OcuCode:   code,
		Message:   message,
		Retryable: retryable,
		Details:   details,
	}
}

func newHelperUnavailable(message string) *HelperError {
	return newHelperError(CodeHelperUnavailable, message, true, nil)
}

func newHelperProtocolError(message string) *HelperError {
	return newHelperError(CodeHelperProtocolError, message, false, nil)
}

func newHelperVersionMismatch(message string) *HelperError {
	return newHelperError(CodeHelperVersionMismatch, message, false, nil)
}
