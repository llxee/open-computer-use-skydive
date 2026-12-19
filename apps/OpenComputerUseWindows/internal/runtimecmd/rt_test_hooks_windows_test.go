//go:build windows

package runtimecmd

import (
	"encoding/json"
)

func init() {
	RegisterProtocolHooks(ProtocolHooks{
		NewFrameReader: nil,
		ParseFrame:     nil,
		EncodeResponse: func(response WireResponse, maxBytes int) ([]byte, error) {
			id := response.ID
			if len(id) == 0 {
				id = json.RawMessage("null")
			}
			obj := map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
			}
			if response.Error != nil {
				data := map[string]any{
					"ocuCode":   response.Error.OcuCode,
					"retryable": response.Error.Retryable,
				}
				if response.Error.Outcome != "" {
					data["outcome"] = response.Error.Outcome
				}
				if response.Error.Details != nil {
					data["details"] = response.Error.Details
				}
				obj["error"] = map[string]any{
					"code":    response.Error.Code,
					"message": response.Error.Message,
					"data":    data,
				}
			} else {
				obj["result"] = response.Result
			}
			raw, err := json.Marshal(obj)
			if err != nil {
				return nil, err
			}
			if len(raw)+1 > maxBytes {
				return nil, ErrWireMessageTooLarge
			}
			return append(raw, '\n'), nil
		},
		EncodeNotification: func(notification WireNotification, maxBytes int) ([]byte, error) {
			obj := map[string]any{
				"jsonrpc": "2.0",
				"method":  notification.Method,
			}
			if notification.Params != nil {
				obj["params"] = notification.Params
			}
			raw, err := json.Marshal(obj)
			if err != nil {
				return nil, err
			}
			if len(raw)+1 > maxBytes {
				return nil, ErrWireMessageTooLarge
			}
			return append(raw, '\n'), nil
		},
	})
}
