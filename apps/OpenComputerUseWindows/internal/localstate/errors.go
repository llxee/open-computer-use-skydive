package localstate

import (
	"errors"
	"fmt"
)

// Sentinel errors returned (wrapped) by the Store implementations.
var (
	ErrClosed                = errors.New("localstate: store is closed")
	ErrNotFound              = errors.New("localstate: not found")
	ErrAlreadyExists         = errors.New("localstate: already exists")
	ErrInvalid               = errors.New("localstate: invalid input")
	ErrInvalidState          = errors.New("localstate: invalid state transition")
	ErrInvalidURI            = errors.New("localstate: invalid resource URI")
	ErrReadOnly              = errors.New("localstate: resource is read-only")
	ErrTooLarge              = errors.New("localstate: payload exceeds size limit")
	ErrQuotaExceeded         = errors.New("localstate: total resource quota exceeded")
	ErrEncryptionUnavailable = errors.New("localstate: encryption required but unavailable")
	ErrCorrupt               = errors.New("localstate: state is corrupt")
	ErrSchemaTooNew          = errors.New("localstate: data schema is newer than supported")
)

func invalidf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

func invalidStatef(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidState, fmt.Sprintf(format, args...))
}

func invalidURIf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidURI, fmt.Sprintf(format, args...))
}
