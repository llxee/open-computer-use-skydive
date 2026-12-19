package runtimecmd

import (
	"crypto/sha256"
	"crypto/subtle"
)

// constantTimeTokenEqual compares fixed-size SHA-256 digests of the provided
// and expected tokens so token verification does not depend on input length.
// The token itself is never logged or included in errors.
func constantTimeTokenEqual(provided, expected string) bool {
	expectedHash := sha256.Sum256([]byte(expected))
	providedHash := sha256.Sum256([]byte(provided))
	return subtle.ConstantTimeCompare(expectedHash[:], providedHash[:]) == 1
}
