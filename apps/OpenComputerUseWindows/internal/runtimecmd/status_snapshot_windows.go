//go:build windows

package runtimecmd

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// runtimeStatusSnapshot is the owner-only live summary consumed by
// `runtime status`. It mirrors the controller-only runtime.state summary and
// binds the sidecar to one runtime instance via the endpoint pipe name (never
// the pipe token), so a stale sibling status.json from a previous/hard-killed
// runtime cannot be applied to a newly published endpoint. It never contains
// the pipe token, action text, or payloads.
type runtimeStatusSnapshot struct {
	RuntimePID         int     `json:"runtimePid"`
	PipeName           string  `json:"pipeName"`
	Version            string  `json:"version"`
	ProtocolVersion    string  `json:"protocolVersion"`
	Profile            string  `json:"profile"`
	ActiveConnectionID *string `json:"activeConnectionId"`
	Session            any     `json:"session"`
}

const runtimeStatusSnapshotTempPrefix = ".status-"

func runtimeStatusSnapshotPath(endpointPath string) string {
	return filepath.Join(filepath.Dir(endpointPath), "status.json")
}

// clearStaleRuntimeStatusSnapshot removes a leftover status.json (for example
// after a hard-kill where deferred cleanup never ran) and best-effort removes
// orphan atomic-write temp files before a new endpoint becomes visible.
func clearStaleRuntimeStatusSnapshot(path string) {
	dir := filepath.Dir(path)
	if entries, err := os.ReadDir(dir); err == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := entry.Name()
			if strings.HasPrefix(name, runtimeStatusSnapshotTempPrefix) && strings.HasSuffix(name, ".tmp") {
				_ = os.Remove(filepath.Join(dir, name))
			}
		}
	}
	_ = os.Remove(path)
}

// runtimeStateResult builds the controller-only runtime.state result. The
// sidecar snapshot uses the same source of truth so status output and
// runtime.state cannot drift.
func (s *pipeServer) runtimeStateResult() map[string]any {
	s.mu.Lock()
	var activeConnectionID any
	if s.activeConnectionID != "" {
		activeConnectionID = s.activeConnectionID
	}
	rt := s.rt
	version := s.version
	s.mu.Unlock()
	var session any
	if rt != nil {
		rt.mu.Lock()
		session = map[string]any{
			"sessionId":       rt.sessionID,
			"epoch":           rt.epoch,
			"sessionRevision": rt.revision,
			"phase":           rt.phaseLocked(),
			"media":           rt.media,
			"execution":       rt.execution,
			"metrics":         rt.metrics.snapshot(),
		}
		rt.mu.Unlock()
	}
	return map[string]any{
		"runtimePid":         os.Getpid(),
		"version":            version,
		"protocolVersion":    ProtocolVersion,
		"profile":            Profile,
		"activeConnectionId": activeConnectionID,
		"session":            session,
	}
}

func (s *pipeServer) runtimeStatusSnapshot() runtimeStatusSnapshot {
	result := s.runtimeStateResult()
	snapshot := runtimeStatusSnapshot{
		RuntimePID:      os.Getpid(),
		PipeName:        s.pipeName,
		Version:         s.version,
		ProtocolVersion: ProtocolVersion,
		Profile:         Profile,
	}
	if activeID, ok := result["activeConnectionId"].(string); ok && activeID != "" {
		snapshot.ActiveConnectionID = &activeID
	}
	snapshot.Session = result["session"]
	return snapshot
}

func writeOwnerOnlyAtomic(path string, id userIdentity, payload []byte, tempPrefix string) error {
	if err := ensureOwnerOnlyDir(filepath.Dir(path), id); err != nil {
		return err
	}
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	tmpPath := filepath.Join(filepath.Dir(path), tempPrefix+hex.EncodeToString(nonce[:])+".tmp")
	sa, err := securityAttributes(ownerOnlyFileSDDL(id))
	if err != nil {
		return err
	}
	tmpPtr, err := windows.UTF16PtrFromString(tmpPath)
	if err != nil {
		return err
	}
	handle, err := windows.CreateFile(
		tmpPtr,
		windows.GENERIC_WRITE,
		0,
		sa,
		windows.CREATE_NEW,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(handle), tmpPath)
	closed := false
	defer func() {
		if !closed {
			_ = file.Close()
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := file.Write(payload); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	closed = true

	fromPtr, err := windows.UTF16PtrFromString(tmpPath)
	if err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	toPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := windows.MoveFileEx(fromPtr, toPtr, windows.MOVEFILE_REPLACE_EXISTING); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func writeRuntimeStatusSnapshotAtomic(path string, id userIdentity, snapshot runtimeStatusSnapshot) error {
	payload, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	return writeOwnerOnlyAtomic(path, id, payload, runtimeStatusSnapshotTempPrefix)
}

func readRuntimeStatusSnapshot(path string, expectedPID int, expectedPipeName, expectedVersion string) (runtimeStatusSnapshot, error) {
	var snapshot runtimeStatusSnapshot
	if expectedPID <= 0 {
		return snapshot, errors.New("invalid expected runtime pid")
	}
	if expectedPipeName == "" {
		return snapshot, errors.New("invalid expected runtime pipe name")
	}
	if expectedVersion == "" {
		return snapshot, errors.New("invalid expected runtime version")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return snapshot, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return runtimeStatusSnapshot{}, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return runtimeStatusSnapshot{}, errors.New("runtime status snapshot has trailing JSON")
	}
	if snapshot.RuntimePID != expectedPID {
		return runtimeStatusSnapshot{}, fmt.Errorf("runtime status snapshot pid %d does not match %d", snapshot.RuntimePID, expectedPID)
	}
	if snapshot.PipeName == "" {
		return runtimeStatusSnapshot{}, errors.New("runtime status snapshot is missing runtime instance")
	}
	if snapshot.PipeName != expectedPipeName {
		return runtimeStatusSnapshot{}, errors.New("runtime status snapshot instance mismatch")
	}
	if snapshot.Version == "" {
		return runtimeStatusSnapshot{}, errors.New("runtime status snapshot version is missing")
	}
	if snapshot.Version != expectedVersion {
		return runtimeStatusSnapshot{}, fmt.Errorf("runtime status snapshot version %q does not match %q", snapshot.Version, expectedVersion)
	}
	if snapshot.ProtocolVersion != ProtocolVersion || snapshot.Profile != Profile {
		return runtimeStatusSnapshot{}, errors.New("runtime status snapshot identity mismatch")
	}
	if snapshot.ActiveConnectionID != nil && (*snapshot.ActiveConnectionID == "" || len(*snapshot.ActiveConnectionID) > 128) {
		return runtimeStatusSnapshot{}, errors.New("runtime status snapshot activeConnectionId is invalid")
	}
	if snapshot.Session != nil {
		if _, ok := snapshot.Session.(map[string]any); !ok {
			return runtimeStatusSnapshot{}, errors.New("runtime status snapshot session must be an object or null")
		}
	}
	return snapshot, nil
}

func removeRuntimeStatusSnapshotIfOwned(path string, expectedPID int, expectedPipeName, expectedVersion string) {
	if _, err := readRuntimeStatusSnapshot(path, expectedPID, expectedPipeName, expectedVersion); err == nil {
		_ = os.Remove(path)
	}
}

func runRuntimeStatusSnapshotLoop(server *pipeServer, id userIdentity, path string, interval time.Duration, stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	if interval <= 0 {
		interval = time.Second
	}
	var last []byte
	writeNow := func() {
		snapshot := server.runtimeStatusSnapshot()
		if snapshot.PipeName == "" || snapshot.Version == "" {
			return
		}
		payload, err := json.Marshal(snapshot)
		if err != nil || bytes.Equal(payload, last) {
			return
		}
		if err := writeOwnerOnlyAtomic(path, id, payload, runtimeStatusSnapshotTempPrefix); err != nil {
			return
		}
		last = append(last[:0], payload...)
	}
	writeNow()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			writeNow()
		}
	}
}

func applyRuntimeStatusSnapshot(status *Status, snapshotPath, expectedPipeName, expectedVersion string) {
	if status == nil || status.RuntimePID <= 0 {
		return
	}
	snapshot, err := readRuntimeStatusSnapshot(snapshotPath, status.RuntimePID, expectedPipeName, expectedVersion)
	if err != nil {
		return
	}
	status.ActiveConnectionID = snapshot.ActiveConnectionID
	status.Session = snapshot.Session
}
