//go:build windows

package runtimecmd

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtcore"
)

const (
	pipeBufferSize  = 64 * 1024
	endpointDirName = "runtime"
	runtimeSubdir   = "OpenComputerUse"
)

var errRuntimeAlreadyRunning = errors.New("runtime already running")

type userIdentity struct {
	sid  string
	hash string
}

func currentUserIdentity() (userIdentity, error) {
	token := windows.GetCurrentProcessToken()
	tokenUser, err := token.GetTokenUser()
	if err != nil {
		return userIdentity{}, err
	}
	sid := tokenUser.User.Sid.String()
	if sid == "" {
		return userIdentity{}, errors.New("empty current user SID")
	}
	sum := sha256.Sum256([]byte(sid))
	return userIdentity{sid: sid, hash: hex.EncodeToString(sum[:8])}, nil
}

func endpointPath() (string, error) {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		cacheDir, err := os.UserCacheDir()
		if err != nil {
			return "", errors.New("LOCALAPPDATA is not available")
		}
		base = cacheDir
	}
	return filepath.Join(base, runtimeSubdir, endpointDirName, "endpoint.json"), nil
}

func ownerOnlyFileSDDL(id userIdentity) string {
	return "D:P(A;;FA;;;" + id.sid + ")"
}

func currentUserAndSystemSDDL(id userIdentity) string {
	return "D:P(A;;GA;;;SY)(A;;GA;;;" + id.sid + ")"
}

func mutexName(id userIdentity) string {
	return `Local\OpenComputerUse.Runtime.` + id.hash + `.Instance`
}

func shutdownEventName(id userIdentity) string {
	return `Local\OpenComputerUse.Runtime.` + id.hash + `.Shutdown`
}

func securityAttributes(sddl string) (*windows.SecurityAttributes, error) {
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return nil, err
	}
	return &windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
	}, nil
}

func ensureOwnerOnlyDir(path string, id userIdentity) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString(ownerOnlyFileSDDL(id))
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(
		path,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil,
		nil,
		dacl,
		nil,
	)
}

func newToken() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

func writeEndpointAtomic(path string, id userIdentity, ep Endpoint) error {
	if err := ensureOwnerOnlyDir(filepath.Dir(path), id); err != nil {
		return err
	}
	payload, err := json.Marshal(ep)
	if err != nil {
		return err
	}
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	tmpPath := filepath.Join(filepath.Dir(path), ".endpoint-"+hex.EncodeToString(nonce[:])+".tmp")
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

func readEndpoint(path string) (Endpoint, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Endpoint{}, err
	}
	var ep Endpoint
	if err := json.Unmarshal(data, &ep); err != nil {
		return Endpoint{}, errors.New("invalid endpoint.json")
	}
	if ep.PipeName == "" || ep.ProtocolVersion != ProtocolVersion || ep.Token == "" || ep.RuntimePID <= 0 {
		return Endpoint{}, errors.New("invalid endpoint.json fields")
	}
	return ep, nil
}

func removeEndpointIfOwned(path, pipeName string, pid int) {
	ep, err := readEndpoint(path)
	if err != nil {
		return
	}
	if ep.PipeName == pipeName && ep.RuntimePID == pid {
		_ = os.Remove(path)
	}
}

func acquireInstanceMutex(id userIdentity) (windows.Handle, error) {
	sa, err := securityAttributes(currentUserAndSystemSDDL(id))
	if err != nil {
		return 0, err
	}
	namePtr, err := windows.UTF16PtrFromString(mutexName(id))
	if err != nil {
		return 0, err
	}
	handle, err := windows.CreateMutex(sa, false, namePtr)
	if err != nil {
		if handle != 0 {
			_ = windows.CloseHandle(handle)
		}
		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return 0, errRuntimeAlreadyRunning
		}
		return 0, err
	}
	return handle, nil
}

func createShutdownEvent(id userIdentity) (windows.Handle, error) {
	sa, err := securityAttributes(currentUserAndSystemSDDL(id))
	if err != nil {
		return 0, err
	}
	namePtr, err := windows.UTF16PtrFromString(shutdownEventName(id))
	if err != nil {
		return 0, err
	}
	handle, err := windows.CreateEvent(sa, 1, 0, namePtr)
	if err != nil {
		if handle != 0 {
			_ = windows.CloseHandle(handle)
		}
		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return 0, errors.New("runtime shutdown event already exists")
		}
		return 0, err
	}
	return handle, nil
}

func openShutdownEventForStatus(id userIdentity) (windows.Handle, error) {
	namePtr, err := windows.UTF16PtrFromString(shutdownEventName(id))
	if err != nil {
		return 0, err
	}
	return windows.OpenEvent(windows.SYNCHRONIZE, false, namePtr)
}

func newPipeName(id userIdentity) (string, error) {
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return "", err
	}
	return `\\.\pipe\ocu-runtime-` + id.hash + `-` + hex.EncodeToString(suffix[:]), nil
}

func probeStatus(version string) Status {
	status := baseStatus(version)
	id, err := currentUserIdentity()
	if err != nil {
		status.State = "stopped"
		status.Reason = "identity_unavailable"
		status.NamedPipe = unavailable("identity_unavailable")
		return status
	}
	path, pathErr := endpointPath()
	if pathErr == nil {
		if _, statErr := os.Stat(path); statErr == nil {
			status.EndpointPresent = true
		}
	}
	eventHandle, openErr := openShutdownEventForStatus(id)
	if openErr != nil {
		status.State = "stopped"
		if status.EndpointPresent {
			status.Reason = "runtime_not_running_stale_endpoint"
		} else {
			status.Reason = "runtime_not_running"
		}
		status.NamedPipe = unavailable("runtime_not_running")
		return status
	}
	defer windows.CloseHandle(eventHandle) //nolint:errcheck

	status.Running = true
	status.NamedPipe = Capability{Status: "available"}
	if waitResult, waitErr := windows.WaitForSingleObject(eventHandle, 0); waitErr == nil && waitResult == windows.WAIT_OBJECT_0 {
		status.State = "stopping"
		status.Reason = "shutdown_requested"
		return status
	}
	status.State = "running"
	status.Reason = ""
	var endpoint Endpoint
	endpointValid := false
	if pathErr == nil {
		if ep, readErr := readEndpoint(path); readErr == nil {
			endpoint = ep
			endpointValid = true
			status.EndpointPresent = true
			status.RuntimePID = ep.RuntimePID
		}
	}
	status.Listening = status.EndpointPresent && status.RuntimePID > 0
	if !status.Listening {
		status.Reason = "endpoint_unavailable"
		status.NamedPipe = unavailable("endpoint_unavailable")
	} else if pathErr == nil && endpointValid {
		applyRuntimeStatusSnapshot(&status, runtimeStatusSnapshotPath(path), endpoint.PipeName, version)
	}
	return status
}

func stopRuntime() error {
	id, err := currentUserIdentity()
	if err != nil {
		return fmt.Errorf("resolve runtime identity: %w", err)
	}
	eventName, err := windows.UTF16PtrFromString(shutdownEventName(id))
	if err != nil {
		return err
	}
	eventHandle, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE|windows.SYNCHRONIZE, false, eventName)
	if err != nil {
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return errors.New("runtime is not running")
		}
		return fmt.Errorf("open runtime shutdown event: %w", err)
	}
	if err := windows.SetEvent(eventHandle); err != nil {
		_ = windows.CloseHandle(eventHandle)
		return fmt.Errorf("signal runtime shutdown: %w", err)
	}
	_ = windows.CloseHandle(eventHandle)

	path, pathErr := endpointPath()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		alive := false
		queryHandle, queryErr := windows.OpenEvent(windows.SYNCHRONIZE, false, eventName)
		if queryErr == nil {
			alive = true
			_ = windows.CloseHandle(queryHandle)
		}
		endpointRemains := false
		if pathErr == nil {
			if _, statErr := os.Stat(path); statErr == nil {
				endpointRemains = true
			}
		}
		if !alive && !endpointRemains {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	return errors.New("timed out waiting for runtime to stop")
}

func serveRuntime(version string) error {
	id, err := currentUserIdentity()
	if err != nil {
		return fmt.Errorf("resolve runtime identity: %w", err)
	}
	path, err := endpointPath()
	if err != nil {
		return fmt.Errorf("resolve runtime endpoint path: %w", err)
	}

	mutexHandle, err := acquireInstanceMutex(id)
	if err != nil {
		if errors.Is(err, errRuntimeAlreadyRunning) {
			return errors.New("runtime is already running for this user")
		}
		return fmt.Errorf("acquire runtime instance mutex: %w", err)
	}
	defer windows.CloseHandle(mutexHandle) //nolint:errcheck

	shutdownEvent, err := createShutdownEvent(id)
	if err != nil {
		return fmt.Errorf("create runtime shutdown event: %w", err)
	}
	shutdownEventClosed := false
	defer func() {
		if !shutdownEventClosed {
			_ = windows.CloseHandle(shutdownEvent)
		}
	}()

	cancelEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return fmt.Errorf("create runtime cancel event: %w", err)
	}
	defer windows.CloseHandle(cancelEvent) //nolint:errcheck

	token, err := newToken()
	if err != nil {
		return fmt.Errorf("generate runtime token: %w", err)
	}
	pipeName, err := newPipeName(id)
	if err != nil {
		return fmt.Errorf("generate runtime pipe name: %w", err)
	}
	listener, err := winio.ListenPipe(pipeName, &winio.PipeConfig{
		// go-winio sets FILE_PIPE_REJECT_REMOTE_CLIENTS for named pipes.
		SecurityDescriptor: currentUserAndSystemSDDL(id),
		InputBufferSize:    pipeBufferSize,
		OutputBufferSize:   pipeBufferSize,
	})
	if err != nil {
		return fmt.Errorf("listen runtime named pipe: %w", err)
	}
	listenerOpen := true
	defer func() {
		if listenerOpen {
			_ = listener.Close()
		}
	}()

	pid := os.Getpid()
	endpoint := Endpoint{
		PipeName:        pipeName,
		ProtocolVersion: ProtocolVersion,
		Token:           token,
		RuntimePID:      pid,
	}
	// Clear any stale sibling status.json (for example after a hard-kill where
	// deferred cleanup did not run) and orphan temp files before the endpoint
	// becomes visible. Probes also bind snapshot reads to this instance's pipe
	// name and version, so a stale snapshot can never update status.
	statusSnapshotPath := runtimeStatusSnapshotPath(path)
	clearStaleRuntimeStatusSnapshot(statusSnapshotPath)

	server := newPipeServer(version, token, listener)
	server.pipeName = pipeName
	server.webrtc = newRuntimeWebRTCAdapter(server.handleWebRTCClosed, server.handleWebRTCControlChannel, server.handleKeyframeRequested)

	// Publish an initial matching snapshot before endpoint.json becomes visible
	// so status probes never observe a matching endpoint without live summary.
	initialSnapshotWritten := false
	if err := writeRuntimeStatusSnapshotAtomic(statusSnapshotPath, id, server.runtimeStatusSnapshot()); err == nil {
		initialSnapshotWritten = true
	}
	if err := writeEndpointAtomic(path, id, endpoint); err != nil {
		if initialSnapshotWritten {
			removeRuntimeStatusSnapshotIfOwned(statusSnapshotPath, pid, pipeName, version)
		}
		return fmt.Errorf("write runtime endpoint: %w", err)
	}
	endpointPresent := true
	defer func() {
		if endpointPresent {
			removeEndpointIfOwned(path, pipeName, pid)
		}
	}()

	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		server.acceptLoop()
	}()

	statusStop := make(chan struct{})
	statusDone := make(chan struct{})
	go runRuntimeStatusSnapshotLoop(server, id, statusSnapshotPath, time.Second, statusStop, statusDone)
	statusSnapshotActive := true
	defer func() {
		if statusSnapshotActive {
			close(statusStop)
			<-statusDone
			removeRuntimeStatusSnapshotIfOwned(statusSnapshotPath, pid, pipeName, version)
		}
	}()

	shutdownByEvent := make(chan struct{})
	watcherDone := make(chan struct{})
	go func() {
		defer close(watcherDone)
		handles := []windows.Handle{shutdownEvent, cancelEvent}
		eventIndex, waitErr := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
		if waitErr == nil && eventIndex == windows.WAIT_OBJECT_0 {
			close(shutdownByEvent)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	select {
	case <-shutdownByEvent:
	case <-sigCh:
		_ = windows.SetEvent(cancelEvent)
	}
	<-watcherDone

	_ = listener.Close()
	listenerOpen = false
	<-acceptDone
	server.closeAllConnections()
	waitGroupWithTimeout(&server.wg, 2*time.Second)
	server.cleanupSession("runtime_stopping", true)
	close(statusStop)
	<-statusDone
	statusSnapshotActive = false
	removeRuntimeStatusSnapshotIfOwned(statusSnapshotPath, pid, pipeName, version)
	removeEndpointIfOwned(path, pipeName, pid)
	endpointPresent = false
	_ = windows.CloseHandle(shutdownEvent)
	shutdownEventClosed = true
	return nil
}

func waitGroupWithTimeout(wg *sync.WaitGroup, timeout time.Duration) {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
	}
}

type pipeServer struct {
	version            string
	token              string
	pipeName           string
	listener           net.Listener
	webrtc             WebRTCAdapter
	activeConnectionID string
	mu                 sync.Mutex
	conns              map[*pipeConn]struct{}
	controller         *pipeConn
	uiConns            map[*pipeConn]struct{}
	rt                 *rtSession
	nextEpoch          int64
	wg                 sync.WaitGroup

	digestKey     [32]byte
	helperCaps    map[string]any
	helperFailure string

	// H-8 fail-closed overlay protection latch (guarded by mu). Set by an
	// authenticated UI connection reporting ok:false via ui.overlayProtection
	// and only cleared by a recovery report from the failing connection or a
	// new UI connection after it disconnected. Never reported = not degraded.
	overlayDegraded       bool
	overlayFailureSurface string
	overlayFailureReason  string
	overlayFailedBy       *pipeConn

	// H-9 runtime-only thinking summary display policy (guarded by mu):
	// "auto" (default) or "off". In-memory only; survives session stop/start
	// while this process lives and resets to "auto" on restart.
	thinkingSummaryPolicy string

	// Runtime-wide safety guard switch (atomic, default enabled). Disabled by
	// OCU_SAFETY_GUARDS at startup or ui.setSafetyGuards at runtime.
	safetyGuardsDisabled atomic.Bool
}

func newPipeServer(version, token string, listener net.Listener) *pipeServer {
	key, _ := rtcore.RandomDigestKey()
	server := &pipeServer{
		version:               version,
		token:                 token,
		listener:              listener,
		conns:                 make(map[*pipeConn]struct{}),
		uiConns:               make(map[*pipeConn]struct{}),
		digestKey:             key,
		helperCaps:            nil,
		thinkingSummaryPolicy: thinkingSummaryAuto,
	}
	server.safetyGuardsDisabled.Store(safetyGuardsDisabledFromEnv())
	return server
}

func (s *pipeServer) acceptLoop() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		pc := &pipeConn{
			server: s,
			conn:   conn,
			writer: bufio.NewWriter(conn),
		}
		s.mu.Lock()
		s.conns[pc] = struct{}{}
		s.mu.Unlock()
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			pc.serve()
			s.remove(pc)
		}()
	}
}

func (s *pipeServer) bindRole(pc *pipeConn, role string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if role == "controller" {
		if s.controller != nil && s.controller != pc {
			return false
		}
		s.controller = pc
	} else if role == "ui" {
		s.uiConns[pc] = struct{}{}
	}
	return true
}

func (s *pipeServer) remove(pc *pipeConn) {
	_ = pc.conn.Close()
	var isController bool
	var wasUI bool
	var ownsSession bool
	s.mu.Lock()
	delete(s.conns, pc)
	if s.controller == pc {
		s.controller = nil
		isController = true
	}
	if _, ok := s.uiConns[pc]; ok {
		delete(s.uiConns, pc)
		wasUI = true
	}
	// The overlay-protection latch is intentionally preserved across UI
	// disconnect. failedBy may point at pc after removal; it is only compared
	// for pointer identity against uiConns keys, never dereferenced, so a new
	// UI connection can clear the latch after the failing connection is gone.
	ownsSession = s.rt != nil && s.rt.owner == pc
	rt := s.rt
	s.mu.Unlock()
	if wasUI && rt != nil {
		rt.onUIDisconnected()
	}
	if isController || ownsSession {
		// Disconnect closes the session immediately; no reconnect or resume.
		s.cleanupSession("controller_disconnected", true)
	}
}

func (s *pipeServer) closeActiveWebRTC() {
	s.mu.Lock()
	connectionID := s.activeConnectionID
	s.activeConnectionID = ""
	s.mu.Unlock()
	if connectionID != "" && s.webrtc != nil {
		_ = s.webrtc.Close(connectionID)
	}
}

func (s *pipeServer) closeAllConnections() {
	s.mu.Lock()
	conns := make([]*pipeConn, 0, len(s.conns))
	for pc := range s.conns {
		conns = append(conns, pc)
	}
	s.mu.Unlock()
	for _, pc := range conns {
		_ = pc.conn.Close()
	}
}
