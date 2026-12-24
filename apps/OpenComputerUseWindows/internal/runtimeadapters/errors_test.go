package runtimeadapters

import (
	"errors"
	"fmt"
	"testing"
)

func TestErrorTemporaryOnlyForTransport(t *testing.T) {
	if (*Error)(nil).Temporary() {
		t.Fatal("nil *Error must not be temporary")
	}
	cases := []struct {
		code string
		want bool
	}{
		{CodeTransport, true},
		{CodeInvalidParams, false},
		{CodeMalformedResponse, false},
		{CodeInvalidUnicode, false},
		{CodeUnsupported, false},
		{CodeClosed, false},
		{CodeImagesUnavailable, false},
		{CodePayloadTooLarge, false},
		{"", false},
	}
	for _, tc := range cases {
		err := &Error{Code: tc.code, Message: "test"}
		if got := err.Temporary(); got != tc.want {
			t.Fatalf("Error{Code:%q}.Temporary() = %t, want %t", tc.code, got, tc.want)
		}
	}

	wrapped := fmt.Errorf("wrapped: %w", wrapCallError("observe", errors.New("transport down")))
	var temporary interface{ Temporary() bool }
	if !errors.As(wrapped, &temporary) || !temporary.Temporary() {
		t.Fatalf("wrapped transport error Temporary() = %v, want true", temporary)
	}
	if ErrorCode(wrapped) != CodeTransport {
		t.Fatalf("ErrorCode = %q, want %q", ErrorCode(wrapped), CodeTransport)
	}

	for _, err := range []error{
		invalidParamsf("bad"),
		malformedf("bad"),
		invalidUnicodef("bad"),
		payloadTooLargef("bad"),
		closedf("bad"),
		wrapCallError("requestImages", errors.New("images/unavailable")),
	} {
		if err.Error() == "" {
			t.Fatal("expected non-empty error text")
		}
		var temp interface{ Temporary() bool }
		if !errors.As(err, &temp) {
			t.Fatalf("error %T does not implement Temporary()", err)
		}
		if temp.Temporary() {
			t.Fatalf("error %v must not be temporary", err)
		}
	}
}
