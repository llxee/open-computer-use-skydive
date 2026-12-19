package rtcore

import (
	"bytes"
	"encoding/json"
)

func newVectorDecoder(data []byte) *json.Decoder {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	return decoder
}
