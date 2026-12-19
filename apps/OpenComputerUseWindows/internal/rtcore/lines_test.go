package rtcore

import (
	"encoding/hex"
	"errors"
	"reflect"
	"testing"
)

type streamVectorFile struct {
	Version string `json:"version"`
	Cases   []struct {
		ID    string `json:"id"`
		Kind  string `json:"kind"`
		Input struct {
			MaxBytes int `json:"maxBytes"`
			Steps    []struct {
				Delta    *string `json:"delta"`
				BytesHex *string `json:"bytesHex"`
			} `json:"steps"`
		} `json:"input"`
		Expected struct {
			Lines         []string `json:"lines"`
			OverflowSteps []int    `json:"overflowSteps"`
			Errors        []struct {
				Step    int    `json:"step"`
				OcuCode string `json:"ocuCode"`
			} `json:"errors"`
			Remainder            string `json:"remainder"`
			HasNonBlankRemainder bool   `json:"hasNonBlankRemainder"`
		} `json:"expected"`
	} `json:"cases"`
}

func TestStreamLineVectors(t *testing.T) {
	var vectors streamVectorFile
	decodeVectorFile(t, "stream-lines.json", &vectors)
	if vectors.Version != "0.1" {
		t.Fatalf("vector version = %q, want 0.1", vectors.Version)
	}
	if len(vectors.Cases) == 0 {
		t.Fatal("no stream line vectors")
	}
	for _, tc := range vectors.Cases {
		if tc.Kind != "stream_lines" {
			t.Fatalf("%s: kind = %q", tc.ID, tc.Kind)
		}
		buf := NewLineBuffer(tc.Input.MaxBytes)
		var gotLines []string
		var gotOverflow []int
		var gotErrors []struct {
			Step    int
			OcuCode string
		}
		for i, step := range tc.Input.Steps {
			var delta string
			switch {
			case step.BytesHex != nil:
				raw, err := hex.DecodeString(*step.BytesHex)
				if err != nil {
					t.Fatalf("%s step %d: invalid bytesHex: %v", tc.ID, i, err)
				}
				delta = string(raw)
			case step.Delta != nil:
				delta = *step.Delta
			default:
				t.Fatalf("%s step %d: missing delta/bytesHex", tc.ID, i)
			}
			lines, overflow, err := buf.Append(delta)
			gotLines = append(gotLines, lines...)
			if overflow {
				gotOverflow = append(gotOverflow, i)
			}
			if err != nil {
				if !errors.Is(err, ErrInvalidUTF8) {
					t.Errorf("%s step %d: error = %v, want ErrInvalidUTF8", tc.ID, i, err)
				}
				gotErrors = append(gotErrors, struct {
					Step    int
					OcuCode string
				}{Step: i, OcuCode: OcuCodeInvalidUTF8})
			}
		}
		if len(gotLines) == 0 {
			gotLines = nil
		}
		wantLines := tc.Expected.Lines
		if len(wantLines) == 0 {
			wantLines = nil
		}
		if !reflect.DeepEqual(gotLines, wantLines) {
			t.Errorf("%s: lines = %#v, want %#v", tc.ID, gotLines, wantLines)
		}
		if len(gotOverflow) == 0 {
			gotOverflow = nil
		}
		wantOverflow := tc.Expected.OverflowSteps
		if len(wantOverflow) == 0 {
			wantOverflow = nil
		}
		if !reflect.DeepEqual(gotOverflow, wantOverflow) {
			t.Errorf("%s: overflow steps = %v, want %v", tc.ID, gotOverflow, wantOverflow)
		}
		if len(gotErrors) != len(tc.Expected.Errors) {
			t.Errorf("%s: errors = %v, want %v", tc.ID, gotErrors, tc.Expected.Errors)
		} else {
			for i := range gotErrors {
				if gotErrors[i].Step != tc.Expected.Errors[i].Step || gotErrors[i].OcuCode != tc.Expected.Errors[i].OcuCode {
					t.Errorf("%s: error[%d] = %+v, want %+v", tc.ID, i, gotErrors[i], tc.Expected.Errors[i])
				}
			}
		}
		if got := buf.HasNonBlankRemainder(); got != tc.Expected.HasNonBlankRemainder {
			t.Errorf("%s: HasNonBlankRemainder = %v, want %v", tc.ID, got, tc.Expected.HasNonBlankRemainder)
		}
		if got := buf.TakeRemainder(); got != tc.Expected.Remainder {
			t.Errorf("%s: TakeRemainder = %q, want %q", tc.ID, got, tc.Expected.Remainder)
		}
		if buf.HasNonBlankRemainder() {
			t.Errorf("%s: HasNonBlankRemainder after TakeRemainder = true", tc.ID)
		}
		if got := buf.TakeRemainder(); got != "" {
			t.Errorf("%s: second TakeRemainder = %q, want empty", tc.ID, got)
		}
	}
}

func TestLineBufferInvalidUTF8KeepsPending(t *testing.T) {
	buf := NewLineBuffer(0)
	if lines, overflow, err := buf.Append("abc"); err != nil || overflow || len(lines) != 0 {
		t.Fatalf("Append(abc) = %v, %v, %v", lines, overflow, err)
	}
	if _, _, err := buf.Append(string([]byte{0xff})); !errors.Is(err, ErrInvalidUTF8) {
		t.Fatalf("Append invalid UTF-8 error = %v, want ErrInvalidUTF8", err)
	}
	lines, overflow, err := buf.Append("\n")
	if err != nil || overflow || !reflect.DeepEqual(lines, []string{"abc"}) {
		t.Fatalf("Append(newline) = %v, %v, %v; want [abc]", lines, overflow, err)
	}
}

func TestLineBufferDefaultLimit(t *testing.T) {
	if DefaultMaxLineBytes != 65536 {
		t.Fatalf("DefaultMaxLineBytes = %d, want 65536", DefaultMaxLineBytes)
	}
	buf := NewLineBuffer(0)
	// A pending buffer of exactly DefaultMaxLineBytes is allowed; one more
	// byte without LF overflows.
	if _, overflow, err := buf.Append(string(make([]byte, DefaultMaxLineBytes))); err != nil || overflow {
		// Note: zero bytes are valid UTF-8; taken as a sanity check on limit.
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		t.Fatalf("exact default pending limit overflowed")
	}
	if _, overflow, err := buf.Append("x"); err != nil || !overflow {
		t.Fatalf("over default pending limit: overflow=%v err=%v", overflow, err)
	}
}
