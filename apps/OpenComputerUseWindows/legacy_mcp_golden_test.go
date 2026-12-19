package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The golden fixtures under testdata/golden/legacy-mcp freeze the legacy MCP
// surface as it behaves when the realtime profile is not negotiated. Keep the
// fixture set deterministic: it must not touch the PowerShell bridge, desktop
// windows, helper processes, or any negotiated realtime responses.

type legacyMCPGoldenCase struct {
	Name     string         `json:"name"`
	Request  map[string]any `json:"request"`
	Response string         `json:"response"`
}

type legacyMCPGoldenManifest struct {
	Description string                `json:"description"`
	Cases       []legacyMCPGoldenCase `json:"cases"`
}

func readLegacyMCPGoldenFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "golden", "legacy-mcp", name))
	if err != nil {
		t.Fatalf("read legacy MCP golden fixture %q: %v", name, err)
	}
	return data
}

func decodeSingleJSONValue(t *testing.T, label string, data []byte) any {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		t.Fatalf("%s is not valid JSON: %v\n%s", label, err, data)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		t.Fatalf("%s has trailing JSON data: %v", label, err)
	}
	return value
}

func canonicalGoldenJSON(t *testing.T, label string, data []byte) []byte {
	t.Helper()
	value := decodeSingleJSONValue(t, label, data)
	canonical, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatalf("canonicalize %s: %v", label, err)
	}
	return canonical
}

func assertLegacyMCPGoldenResponse(t *testing.T, name string, want, got []byte) {
	t.Helper()
	wantCanonical := canonicalGoldenJSON(t, name+" fixture", want)
	gotCanonical := canonicalGoldenJSON(t, name+" response", got)
	if !bytes.Equal(wantCanonical, gotCanonical) {
		t.Fatalf("legacy MCP response mismatch for %q\nwant:\n%s\n\ngot:\n%s", name, wantCanonical, gotCanonical)
	}
}

func loadLegacyMCPGoldenManifest(t *testing.T) legacyMCPGoldenManifest {
	t.Helper()
	data := readLegacyMCPGoldenFile(t, "cases.json")
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var manifest legacyMCPGoldenManifest
	if err := decoder.Decode(&manifest); err != nil {
		t.Fatalf("decode legacy MCP golden manifest: %v", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		t.Fatalf("legacy MCP golden manifest has trailing JSON data: %v", err)
	}
	if len(manifest.Cases) == 0 {
		t.Fatal("legacy MCP golden manifest has no cases")
	}
	seen := make(map[string]bool, len(manifest.Cases))
	for _, tc := range manifest.Cases {
		if tc.Name == "" || tc.Request == nil || tc.Response == "" {
			t.Fatalf("legacy MCP golden case is incomplete: %#v", tc)
		}
		if seen[tc.Name] {
			t.Fatalf("duplicate legacy MCP golden case %q", tc.Name)
		}
		seen[tc.Name] = true
		if params, ok := tc.Request["params"].(map[string]any); ok {
			if _, negotiated := params["profile"]; negotiated {
				t.Fatalf("legacy MCP golden case %q must not negotiate a realtime profile", tc.Name)
			}
		}
	}
	for _, required := range []string{
		"initialize_without_realtime_profile",
		"tools_list",
		"tools_call_unknown_tool",
		"tools_call_invalid_params",
	} {
		if !seen[required] {
			t.Fatalf("legacy MCP golden manifest is missing required case %q", required)
		}
	}
	return manifest
}

func TestLegacyMCPGoldenResponses(t *testing.T) {
	manifest := loadLegacyMCPGoldenManifest(t)
	for _, tc := range manifest.Cases {
		tc := tc
		t.Run(tc.Name, func(t *testing.T) {
			svc := newService()
			svc.runBridge = func(psRequest) (*psResponse, error) {
				t.Fatalf("legacy golden case %q must not invoke the PowerShell bridge", tc.Name)
				return nil, nil
			}
			response := handleMCPRequest(tc.Request, svc)
			if response == nil {
				t.Fatalf("handleMCPRequest returned nil for %q", tc.Name)
			}
			if response["jsonrpc"] != "2.0" {
				t.Fatalf("jsonrpc = %v, want 2.0", response["jsonrpc"])
			}
			if !reflect.DeepEqual(response["id"], tc.Request["id"]) {
				t.Fatalf("id = %#v, want %#v", response["id"], tc.Request["id"])
			}
			got, err := json.Marshal(response)
			if err != nil {
				t.Fatalf("marshal response: %v", err)
			}
			want := readLegacyMCPGoldenFile(t, tc.Response)
			assertLegacyMCPGoldenResponse(t, tc.Name, want, got)
		})
	}
}

func TestLegacyMCPStdioGoldenSession(t *testing.T) {
	manifest := loadLegacyMCPGoldenManifest(t)
	var input strings.Builder
	for _, tc := range manifest.Cases {
		line, err := json.Marshal(tc.Request)
		if err != nil {
			t.Fatalf("marshal request %q: %v", tc.Name, err)
		}
		input.Write(line)
		input.WriteByte('\n')
		if tc.Name == "initialize_without_realtime_profile" {
			input.WriteString("{\"jsonrpc\":\"2.0\",\"method\":\"notifications/initialized\"}\n")
		}
	}

	var output bytes.Buffer
	if err := runMCP(strings.NewReader(input.String()), &output); err != nil {
		t.Fatalf("runMCP failed: %v", err)
	}
	got := output.String()
	if got == "" {
		t.Fatal("runMCP wrote no responses")
	}
	if !strings.HasSuffix(got, "\n") || strings.Contains(got, "\r") {
		t.Fatalf("stdio responses must be LF-terminated JSON lines, got %q", got)
	}
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != len(manifest.Cases) {
		t.Fatalf("stdio output line count = %d, want %d (notification must not produce a line):\n%s", len(lines), len(manifest.Cases), got)
	}
	for index, line := range lines {
		if line == "" || strings.TrimSpace(line) != line {
			t.Fatalf("stdio output line %d is not one compact JSON-RPC line: %q", index+1, line)
		}
		value := decodeSingleJSONValue(t, fmt.Sprintf("stdio line %d", index+1), []byte(line))
		object, ok := value.(map[string]any)
		if !ok || object["jsonrpc"] != "2.0" {
			t.Fatalf("stdio output line %d is not a JSON-RPC 2.0 object: %s", index+1, line)
		}
		tc := manifest.Cases[index]
		if !reflect.DeepEqual(object["id"], tc.Request["id"]) {
			t.Fatalf("stdio output line %d id = %#v, want %#v", index+1, object["id"], tc.Request["id"])
		}
		want := readLegacyMCPGoldenFile(t, tc.Response)
		assertLegacyMCPGoldenResponse(t, "stdio "+tc.Name, want, []byte(line))
	}
}
