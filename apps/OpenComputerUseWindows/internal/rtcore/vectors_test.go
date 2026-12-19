package rtcore

import (
	"os"
	"path/filepath"
	"testing"
)

func readRealtimeVector(t *testing.T, name string) []byte {
	t.Helper()
	candidates := []string{
		filepath.Join("..", "..", "testdata", "realtime", name),
		filepath.Join("..", "..", "..", "testdata", "realtime", name),
		filepath.Join("testdata", "realtime", name),
	}
	for _, candidate := range candidates {
		data, err := os.ReadFile(candidate)
		if err == nil {
			return data
		}
	}
	t.Fatalf("shared realtime vector %q not found (tried %v)", name, candidates)
	return nil
}

func decodeVectorFile(t *testing.T, name string, target any) []byte {
	t.Helper()
	data := readRealtimeVector(t, name)
	decoder := newVectorDecoder(data)
	if err := decoder.Decode(target); err != nil {
		t.Fatalf("decode vector %q: %v", name, err)
	}
	return data
}
