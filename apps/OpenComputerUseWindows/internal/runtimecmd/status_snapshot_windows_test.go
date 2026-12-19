//go:build windows

package runtimecmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	testStatusVersion  = "1.1.7-test"
	testStatusPipeName = `\\.\pipe\ocu-runtime-test-instance`
)

func testStatusIdentity(t *testing.T) userIdentity {
	t.Helper()
	id, err := currentUserIdentity()
	if err != nil {
		t.Fatalf("resolve current user identity: %v", err)
	}
	return id
}

func waitForStatusSnapshot(t *testing.T, path string, expectedPID int, expectedPipeName, expectedVersion string, predicate func(runtimeStatusSnapshot) bool) runtimeStatusSnapshot {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		snapshot, err := readRuntimeStatusSnapshot(path, expectedPID, expectedPipeName, expectedVersion)
		if err == nil && predicate(snapshot) {
			return snapshot
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for status snapshot at %s", path)
	return runtimeStatusSnapshot{}
}

func validStatusSnapshotPayload(t *testing.T, overrides map[string]any, omit ...string) []byte {
	t.Helper()
	fields := map[string]any{
		"runtimePid":         os.Getpid(),
		"pipeName":           testStatusPipeName,
		"version":            testStatusVersion,
		"protocolVersion":    ProtocolVersion,
		"profile":            Profile,
		"activeConnectionId": nil,
		"session":            nil,
	}
	for key, value := range overrides {
		fields[key] = value
	}
	for _, key := range omit {
		delete(fields, key)
	}
	payload, err := json.Marshal(fields)
	if err != nil {
		t.Fatalf("marshal status snapshot payload: %v", err)
	}
	return payload
}

func TestRuntimeStatusSnapshotWriteReadAndOwnership(t *testing.T) {
	id := testStatusIdentity(t)
	path := filepath.Join(t.TempDir(), "status.json")
	activeID := "conn_live_1"
	written := runtimeStatusSnapshot{
		RuntimePID:         os.Getpid(),
		PipeName:           testStatusPipeName,
		Version:            testStatusVersion,
		ProtocolVersion:    ProtocolVersion,
		Profile:            Profile,
		ActiveConnectionID: &activeID,
		Session: map[string]any{
			"sessionId": "ses_test",
			"epoch":     int64(2),
			"phase":     "attached",
			"metrics":   map[string]any{"clock": "qpc"},
		},
	}
	if err := writeRuntimeStatusSnapshotAtomic(path, id, written); err != nil {
		t.Fatalf("write snapshot: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read snapshot file: %v", err)
	}
	if strings.Contains(string(raw), "token") {
		t.Fatalf("status snapshot must not contain token: %s", raw)
	}
	if !strings.Contains(string(raw), `"pipeName"`) {
		t.Fatalf("status snapshot must bind the runtime instance pipe name: %s", raw)
	}
	got, err := readRuntimeStatusSnapshot(path, os.Getpid(), testStatusPipeName, testStatusVersion)
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	if got.PipeName != testStatusPipeName || got.RuntimePID != written.RuntimePID || got.Version != testStatusVersion || got.ProtocolVersion != ProtocolVersion || got.Profile != Profile {
		t.Fatalf("snapshot identity mismatch: %#v", got)
	}
	if got.ActiveConnectionID == nil || *got.ActiveConnectionID != activeID {
		t.Fatalf("activeConnectionId = %v, want %q", got.ActiveConnectionID, activeID)
	}
	session, ok := got.Session.(map[string]any)
	if !ok || session["sessionId"] != "ses_test" || session["phase"] != "attached" {
		t.Fatalf("session snapshot mismatch: %#v", got.Session)
	}
	if _, err := readRuntimeStatusSnapshot(path, os.Getpid()+1, testStatusPipeName, testStatusVersion); err == nil {
		t.Fatal("snapshot with mismatched runtime pid must be rejected")
	}
	if _, err := readRuntimeStatusSnapshot(path, os.Getpid(), testStatusPipeName+"-stale", testStatusVersion); err == nil {
		t.Fatal("snapshot with mismatched runtime instance pipe must be rejected")
	}
	if _, err := readRuntimeStatusSnapshot(path, os.Getpid(), testStatusPipeName, testStatusVersion+"-stale"); err == nil {
		t.Fatal("snapshot with mismatched runtime version must be rejected")
	}
	if _, err := readRuntimeStatusSnapshot(path, os.Getpid(), "", testStatusVersion); err == nil {
		t.Fatal("snapshot read without expected runtime instance must be rejected")
	}

	removeRuntimeStatusSnapshotIfOwned(path, os.Getpid()+1, testStatusPipeName, testStatusVersion)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("mismatched pid must not remove snapshot: %v", err)
	}
	removeRuntimeStatusSnapshotIfOwned(path, os.Getpid(), testStatusPipeName+"-stale", testStatusVersion)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("mismatched instance must not remove snapshot: %v", err)
	}
	removeRuntimeStatusSnapshotIfOwned(path, os.Getpid(), testStatusPipeName, testStatusVersion+"-stale")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("mismatched version must not remove snapshot: %v", err)
	}
	removeRuntimeStatusSnapshotIfOwned(path, os.Getpid(), testStatusPipeName, testStatusVersion)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("matching pid/instance/version should remove snapshot, stat err = %v", err)
	}
}

func TestRuntimeStatusSnapshotRejectsUnknownFieldsAndNonObjectSession(t *testing.T) {
	id := testStatusIdentity(t)
	dir := t.TempDir()

	unknownCases := []struct {
		name    string
		payload []byte
	}{
		{
			name:    "unknown field",
			payload: validStatusSnapshotPayload(t, map[string]any{"token": "leak"}),
		},
		{
			name:    "non-object session",
			payload: validStatusSnapshotPayload(t, map[string]any{"session": []any{"bad"}}),
		},
		{
			name:    "missing instance pipe",
			payload: validStatusSnapshotPayload(t, nil, "pipeName"),
		},
		{
			name:    "missing version",
			payload: validStatusSnapshotPayload(t, nil, "version"),
		},
	}
	for _, tt := range unknownCases {
		path := filepath.Join(dir, strings.ReplaceAll(tt.name, " ", "-")+".json")
		if err := writeOwnerOnlyAtomic(path, id, tt.payload, ".status-"); err != nil {
			t.Fatalf("write %s fixture: %v", tt.name, err)
		}
		if _, err := readRuntimeStatusSnapshot(path, os.Getpid(), testStatusPipeName, testStatusVersion); err == nil {
			t.Fatalf("snapshot with %s must be rejected", tt.name)
		}
	}
}

func TestRuntimeStatusSnapshotClearStaleFiles(t *testing.T) {
	id := testStatusIdentity(t)
	dir := t.TempDir()
	staleStatus := filepath.Join(dir, "status.json")
	orphanTemp := filepath.Join(dir, ".status-deadbeef.tmp")
	unrelatedTemp := filepath.Join(dir, ".status-not-ours.log")
	endpoint := filepath.Join(dir, "endpoint.json")
	payload := validStatusSnapshotPayload(t, map[string]any{"version": "old-version"})
	if err := writeOwnerOnlyAtomic(staleStatus, id, payload, runtimeStatusSnapshotTempPrefix); err != nil {
		t.Fatalf("write stale status fixture: %v", err)
	}
	for _, path := range []string{orphanTemp, unrelatedTemp, endpoint} {
		if err := os.WriteFile(path, payload, 0o600); err != nil {
			t.Fatalf("write fixture %s: %v", path, err)
		}
	}

	clearStaleRuntimeStatusSnapshot(staleStatus)

	if _, err := os.Stat(staleStatus); !os.IsNotExist(err) {
		t.Fatalf("stale status.json should be removed, stat err = %v", err)
	}
	if _, err := os.Stat(orphanTemp); !os.IsNotExist(err) {
		t.Fatalf("orphan .status-*.tmp should be removed, stat err = %v", err)
	}
	if _, err := os.Stat(unrelatedTemp); err != nil {
		t.Fatalf("non-matching sibling file must remain: %v", err)
	}
	if _, err := os.Stat(endpoint); err != nil {
		t.Fatalf("endpoint.json must remain: %v", err)
	}
}

func TestRuntimeStateResultAndStatusSnapshotShareSummary(t *testing.T) {
	empty := &pipeServer{version: testStatusVersion, pipeName: testStatusPipeName}
	result := empty.runtimeStateResult()
	if result["runtimePid"] != os.Getpid() || result["version"] != testStatusVersion || result["protocolVersion"] != ProtocolVersion || result["profile"] != Profile {
		t.Fatalf("unexpected runtime state identity: %#v", result)
	}
	if _, ok := result["pipeName"]; ok {
		t.Fatalf("controller runtime.state must not expose the runtime instance pipe: %#v", result)
	}
	if result["activeConnectionId"] != nil || result["session"] != nil {
		t.Fatalf("expected nil activeConnectionId/session, got %#v", result)
	}
	emptySnapshot := empty.runtimeStatusSnapshot()
	if emptySnapshot.PipeName != testStatusPipeName {
		t.Fatalf("status snapshot pipeName = %q", emptySnapshot.PipeName)
	}
	if emptySnapshot.ActiveConnectionID != nil || emptySnapshot.Session != nil {
		t.Fatalf("unexpected empty snapshot fields: %#v", emptySnapshot)
	}

	server := &pipeServer{version: testStatusVersion, pipeName: testStatusPipeName, activeConnectionID: "conn_42"}
	snapshot := server.runtimeStatusSnapshot()
	if snapshot.ActiveConnectionID == nil || *snapshot.ActiveConnectionID != "conn_42" {
		t.Fatalf("status snapshot activeConnectionId = %v", snapshot.ActiveConnectionID)
	}
	if snapshot.PipeName != testStatusPipeName || snapshot.RuntimePID != os.Getpid() || snapshot.ProtocolVersion != ProtocolVersion {
		t.Fatalf("status snapshot identity mismatch: %#v", snapshot)
	}
}

func TestApplyRuntimeStatusSnapshotUpdatesLiveSummaryOnlyWhenMatching(t *testing.T) {
	id := testStatusIdentity(t)
	path := filepath.Join(t.TempDir(), "status.json")
	activeID := "conn_live"
	if err := writeRuntimeStatusSnapshotAtomic(path, id, runtimeStatusSnapshot{
		RuntimePID:         os.Getpid(),
		PipeName:           testStatusPipeName,
		Version:            testStatusVersion,
		ProtocolVersion:    ProtocolVersion,
		Profile:            Profile,
		ActiveConnectionID: &activeID,
		Session:            map[string]any{"sessionId": "ses_live", "media": "streaming"},
	}); err != nil {
		t.Fatalf("write snapshot: %v", err)
	}
	status := &Status{RuntimePID: os.Getpid()}
	applyRuntimeStatusSnapshot(status, path, testStatusPipeName, testStatusVersion)
	if status.ActiveConnectionID == nil || *status.ActiveConnectionID != activeID {
		t.Fatalf("activeConnectionId = %v", status.ActiveConnectionID)
	}
	if session, ok := status.Session.(map[string]any); !ok || session["sessionId"] != "ses_live" {
		t.Fatalf("session = %#v", status.Session)
	}

	otherPID := &Status{RuntimePID: os.Getpid() + 1}
	applyRuntimeStatusSnapshot(otherPID, path, testStatusPipeName, testStatusVersion)
	if otherPID.ActiveConnectionID != nil || otherPID.Session != nil {
		t.Fatalf("mismatched pid must not update status: %#v", otherPID)
	}
	otherInstance := &Status{RuntimePID: os.Getpid()}
	applyRuntimeStatusSnapshot(otherInstance, path, testStatusPipeName+"-stale", testStatusVersion)
	if otherInstance.ActiveConnectionID != nil || otherInstance.Session != nil {
		t.Fatalf("mismatched instance must not update status: %#v", otherInstance)
	}
	otherVersion := &Status{RuntimePID: os.Getpid()}
	applyRuntimeStatusSnapshot(otherVersion, path, testStatusPipeName, testStatusVersion+"-stale")
	if otherVersion.ActiveConnectionID != nil || otherVersion.Session != nil {
		t.Fatalf("mismatched version must not update status: %#v", otherVersion)
	}
}

func TestRuntimeStatusSnapshotLoopPublishesAndStops(t *testing.T) {
	id := testStatusIdentity(t)
	path := filepath.Join(t.TempDir(), "status.json")
	server := &pipeServer{version: "loop-test", pipeName: testStatusPipeName, activeConnectionID: "conn_1"}
	stop := make(chan struct{})
	done := make(chan struct{})
	go runRuntimeStatusSnapshotLoop(server, id, path, 15*time.Millisecond, stop, done)

	first := waitForStatusSnapshot(t, path, os.Getpid(), testStatusPipeName, "loop-test", func(s runtimeStatusSnapshot) bool {
		return s.ActiveConnectionID != nil && *s.ActiveConnectionID == "conn_1"
	})
	if first.Version != "loop-test" || first.PipeName != testStatusPipeName {
		t.Fatalf("version = %q pipeName = %q", first.Version, first.PipeName)
	}

	server.mu.Lock()
	server.activeConnectionID = "conn_2"
	server.mu.Unlock()
	waitForStatusSnapshot(t, path, os.Getpid(), testStatusPipeName, "loop-test", func(s runtimeStatusSnapshot) bool {
		return s.ActiveConnectionID != nil && *s.ActiveConnectionID == "conn_2"
	})

	close(stop)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("status snapshot loop did not stop")
	}
	removeRuntimeStatusSnapshotIfOwned(path, os.Getpid(), testStatusPipeName, "loop-test")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("snapshot should be removed, stat err = %v", err)
	}
}
