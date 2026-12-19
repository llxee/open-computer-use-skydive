package overlay

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"sync"
)

const maxCachedCommands = 512

// Ack is the idempotent acknowledgement returned by Annotate.
type Ack struct {
	DocumentID  string `json:"documentId"`
	Revision    int64  `json:"revision"`
	CanvasCount int    `json:"canvasCount"`
	ShapeCount  int    `json:"shapeCount"`
	OpsHash     string `json:"opsHash"`
}

type ackRecord struct {
	revision int64
	hash     string
	ack      Ack
}

type commandRecord struct {
	fingerprint string
	result      ClearResult
}

// ClearRequest is an overlay.clear command. Exactly one of DocumentID or All
// must be selected. Revision (single-document only) is the requested
// post-change revision and must equal current revision + 1 (CAS); when nil the
// service allocates current revision + 1. CommandID makes the command
// idempotent.
type ClearRequest struct {
	CommandID  string `json:"commandId,omitempty"`
	DocumentID string `json:"documentId,omitempty"`
	All        bool   `json:"all,omitempty"`
	Revision   *int64 `json:"revision,omitempty"`
}

// ClearResult reports the revisions produced by Clear.
type ClearResult struct {
	CommandID         string           `json:"commandId,omitempty"`
	DocumentID        string           `json:"documentId,omitempty"`
	All               bool             `json:"all,omitempty"`
	Revision          int64            `json:"revision,omitempty"`
	DocumentRevisions map[string]int64 `json:"documentRevisions,omitempty"`
	DocumentsCleared  int              `json:"documentsCleared"`
}

func cloneClearResult(r ClearResult) ClearResult {
	out := r
	if r.DocumentRevisions != nil {
		out.DocumentRevisions = make(map[string]int64, len(r.DocumentRevisions))
		for k, v := range r.DocumentRevisions {
			out.DocumentRevisions[k] = v
		}
	}
	return out
}

// DocumentSummary is the small, text-free document view exposed by State.
type DocumentSummary struct {
	DocumentID  string `json:"documentId"`
	Revision    int64  `json:"revision"`
	CanvasCount int    `json:"canvasCount"`
	ShapeCount  int    `json:"shapeCount"`
}

// ServiceState is the overlay.state summary. It intentionally contains no
// shape text or full document payloads; use Get for checkpoint/resource
// retrieval.
type ServiceState struct {
	DocumentCount int               `json:"documentCount"`
	CanvasCount   int               `json:"canvasCount"`
	ShapeCount    int               `json:"shapeCount"`
	Documents     []DocumentSummary `json:"documents"`
	Cursor        CursorSnapshot    `json:"cursor"`
	Limits        Limits            `json:"limits"`
}

// TurnEndedResult reports notification cleanup results.
type TurnEndedResult struct {
	ClearedDocuments  int              `json:"clearedDocuments"`
	DocumentRevisions map[string]int64 `json:"documentRevisions,omitempty"`
	Cursor            CursorSnapshot   `json:"cursor"`
}

// SessionCleanupResult reports session-stop cleanup results.
type SessionCleanupResult struct {
	RemovedDocuments int            `json:"removedDocuments"`
	Cursor           CursorSnapshot `json:"cursor"`
}

// ServiceConfig configures an OverlayService. Zero values use defaults.
type ServiceConfig struct {
	Limits  *Limits
	Cursor  CursorConfig
	Windows WindowLookup
}

// Service is the single state machine for overlay documents, revisions,
// limits and cleanup. All methods are concurrency-safe.
type Service struct {
	mu           sync.Mutex
	limits       Limits
	docs         map[string]*OverlayDocument
	lastAck      map[string]ackRecord
	commands     map[string]commandRecord
	commandOrder []string
	cursor       *CursorController
	windows      WindowLookup
}

// NewService creates a service with default limits and cursor configuration.
func NewService() *Service {
	return NewServiceWithConfig(ServiceConfig{})
}

// NewServiceWithConfig creates a service with the supplied configuration.
func NewServiceWithConfig(cfg ServiceConfig) *Service {
	limits := DefaultLimits()
	if cfg.Limits != nil {
		limits = cfg.Limits.normalized()
	}
	return &Service{
		limits:   limits,
		docs:     make(map[string]*OverlayDocument),
		lastAck:  make(map[string]ackRecord),
		commands: make(map[string]commandRecord),
		cursor:   NewCursorController(cfg.Cursor),
		windows:  cfg.Windows,
	}
}

// Limits returns the effective limits.
func (s *Service) Limits() Limits {
	return s.limits
}

// Cursor returns the service's cursor controller.
func (s *Service) Cursor() *CursorController {
	return s.cursor
}

// CursorMove resolves and applies a cursor move using the configured window
// lookup. It never blocks on the animation; use Cursor().Wait for
// awaitSettled.
func (s *Service) CursorMove(req CursorMoveRequest) (CursorMoveAck, error) {
	return s.cursor.Move(req, s.windows)
}

func revisionConflict(current int64, detail string) *Error {
	return &Error{Code: CodeRevisionConflict, CurrentRevision: current, Detail: detail}
}

func ackFromDocument(doc *OverlayDocument, hash string) Ack {
	ack := Ack{
		DocumentID:  doc.DocumentID,
		Revision:    doc.Revision,
		CanvasCount: len(doc.Canvases),
		OpsHash:     hash,
	}
	for i := range doc.Canvases {
		ack.ShapeCount += len(doc.Canvases[i].Shapes)
	}
	return ack
}

// Annotate applies put/remove/clear operations to a document.
//
// expectedRevision, when non-nil, is the exact revision the document must have
// after this call (the overlay.annotate.revision field): 1 for a new document,
// otherwise current revision + 1. When nil the service allocates current
// revision + 1 (1 for a new document).
//
// Idempotency: replaying the same (documentId, revision, ops hash) while the
// document is still at that revision returns the original ack. Reusing an
// already-applied revision with different ops, or submitting an old or
// skipped revision, returns overlay/revision_conflict with CurrentRevision.
// Any validation/limit failure leaves the current document untouched.
func (s *Service) Annotate(documentID string, ops []Op, expectedRevision *int64) (Ack, error) {
	if err := checkID(documentID, s.limits, "documentId"); err != nil {
		return Ack{}, err
	}
	if len(ops) == 0 {
		return Ack{}, newError(CodeInvalidOperation, "ops", "ops must not be empty")
	}
	hash, herr := hashOps(ops)
	if herr != nil {
		return Ack{}, herr
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	current, exists := s.docs[documentID]
	var currentRev int64
	if exists {
		currentRev = current.Revision
	}
	var target int64
	if expectedRevision == nil {
		target = currentRev + 1
	} else {
		target = *expectedRevision
		if target < 1 {
			return Ack{}, revisionConflict(currentRev, "revision must be >= 1")
		}
	}

	if exists {
		if rec, ok := s.lastAck[documentID]; ok && rec.revision == target && current.Revision == target && rec.hash == hash {
			return rec.ack, nil
		}
		if target == currentRev {
			return Ack{}, revisionConflict(currentRev, "revision already applied with different operations")
		}
		if target < currentRev {
			return Ack{}, revisionConflict(currentRev, "stale revision")
		}
		if target > currentRev+1 {
			return Ack{}, revisionConflict(currentRev, "revision must equal current revision + 1")
		}
	} else if target != 1 {
		return Ack{}, revisionConflict(0, "new document must start at revision 1")
	}

	var next OverlayDocument
	if exists {
		next = current.Clone()
	} else {
		next = OverlayDocument{DocumentID: documentID, Revision: 1}
	}
	if err := applyOps(&next, ops, s.limits); err != nil {
		return Ack{}, err
	}
	next.Revision = target
	if err := validateDocument(&next, s.limits); err != nil {
		return Ack{}, err
	}
	if err := checkDocumentSize(&next, s.limits); err != nil {
		return Ack{}, err
	}
	ack := ackFromDocument(&next, hash)
	s.docs[documentID] = &next
	s.lastAck[documentID] = ackRecord{revision: target, hash: hash, ack: ack}
	return ack, nil
}

// Get returns a deep copy of a document for checkpoint/resource retrieval.
func (s *Service) Get(documentID string) (OverlayDocument, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.docs[documentID]
	if !ok {
		return OverlayDocument{}, newError(CodeDocumentNotFound, "documentId", "document not found")
	}
	return doc.Clone(), nil
}

// State returns a text-free summary of all documents, cursor state and limits.
func (s *Service) State() ServiceState {
	cursorSnap := s.cursor.State()
	s.mu.Lock()
	defer s.mu.Unlock()
	state := ServiceState{
		DocumentCount: len(s.docs),
		Documents:     make([]DocumentSummary, 0, len(s.docs)),
		Cursor:        cursorSnap,
		Limits:        s.limits,
	}
	ids := make([]string, 0, len(s.docs))
	for id := range s.docs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		doc := s.docs[id]
		summary := DocumentSummary{
			DocumentID:  doc.DocumentID,
			Revision:    doc.Revision,
			CanvasCount: len(doc.Canvases),
		}
		for i := range doc.Canvases {
			summary.ShapeCount += len(doc.Canvases[i].Shapes)
		}
		state.CanvasCount += summary.CanvasCount
		state.ShapeCount += summary.ShapeCount
		state.Documents = append(state.Documents, summary)
	}
	return state
}

func clearRequestFingerprint(req ClearRequest) string {
	raw, err := json.Marshal(req)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (s *Service) rememberCommandLocked(commandID, fingerprint string, result ClearResult) {
	if _, exists := s.commands[commandID]; !exists {
		s.commandOrder = append(s.commandOrder, commandID)
	}
	s.commands[commandID] = commandRecord{fingerprint: fingerprint, result: cloneClearResult(result)}
	for len(s.commandOrder) > maxCachedCommands {
		oldest := s.commandOrder[0]
		s.commandOrder = s.commandOrder[1:]
		delete(s.commands, oldest)
	}
}

// Clear implements overlay.clear. Exactly one of DocumentID or All must be
// set. Single-document clears accept an optional CAS Revision (post-change
// revision, must equal current+1) and increment the document revision; all=true
// clears every document's canvases and increments every document revision.
// CommandID makes the entire call idempotent (same commandId + same request
// returns the cached result, reusing a commandId with a different request
// fails with overlay/invalid_operation).
func (s *Service) Clear(req ClearRequest) (ClearResult, error) {
	if req.All && req.DocumentID != "" {
		return ClearResult{}, newError(CodeInvalidOperation, "all", "all=true must not be combined with documentId")
	}
	if !req.All && req.DocumentID == "" {
		return ClearResult{}, newError(CodeInvalidOperation, "documentId", "clear requires documentId or all=true")
	}
	if req.All && req.Revision != nil {
		return ClearResult{}, newError(CodeInvalidOperation, "revision", "revision is only valid for single-document clear")
	}
	fingerprint := clearRequestFingerprint(req)

	s.mu.Lock()
	defer s.mu.Unlock()

	if req.CommandID != "" {
		if rec, ok := s.commands[req.CommandID]; ok {
			if rec.fingerprint != fingerprint {
				return ClearResult{}, newError(CodeInvalidOperation, "commandId", "commandId already used with a different request")
			}
			return cloneClearResult(rec.result), nil
		}
	}

	var result ClearResult
	if req.All {
		result = ClearResult{
			CommandID:         req.CommandID,
			All:               true,
			DocumentRevisions: make(map[string]int64, len(s.docs)),
			DocumentsCleared:  len(s.docs),
		}
		for id, doc := range s.docs {
			doc.Canvases = nil
			doc.Revision++
			result.DocumentRevisions[id] = doc.Revision
			delete(s.lastAck, id)
		}
		if len(result.DocumentRevisions) == 0 {
			result.DocumentRevisions = nil
		}
	} else {
		doc, ok := s.docs[req.DocumentID]
		if !ok {
			return ClearResult{}, newError(CodeDocumentNotFound, "documentId", "document not found")
		}
		target := doc.Revision + 1
		if req.Revision != nil && *req.Revision != target {
			return ClearResult{}, revisionConflict(doc.Revision, "revision must equal current revision + 1")
		}
		doc.Canvases = nil
		doc.Revision = target
		delete(s.lastAck, doc.DocumentID)
		result = ClearResult{
			CommandID:        req.CommandID,
			DocumentID:       doc.DocumentID,
			Revision:         target,
			DocumentsCleared: 1,
		}
	}

	if req.CommandID != "" {
		s.rememberCommandLocked(req.CommandID, fingerprint, result)
	}
	return cloneClearResult(result), nil
}

// TurnEnded implements notifications/turn-ended cleanup: all annotation
// documents are emptied with their revisions incremented (session stays
// alive), idempotency state for the prior content is invalidated, and the
// cursor stops/hides while pending awaitSettled waiters are cancelled.
func (s *Service) TurnEnded() TurnEndedResult {
	s.mu.Lock()
	result := TurnEndedResult{
		ClearedDocuments:  len(s.docs),
		DocumentRevisions: make(map[string]int64, len(s.docs)),
	}
	for id, doc := range s.docs {
		doc.Canvases = nil
		doc.Revision++
		result.DocumentRevisions[id] = doc.Revision
		delete(s.lastAck, id)
	}
	if len(result.DocumentRevisions) == 0 {
		result.DocumentRevisions = nil
	}
	// Cached overlay.clear command results are tied to the prior turn's
	// revisions and must not be replayed after TurnEnded bumped them.
	s.commands = make(map[string]commandRecord)
	s.commandOrder = nil
	s.mu.Unlock()
	result.Cursor = s.cursor.TurnEnded()
	return result
}

// SessionCleanup implements session.stop/takeover cleanup: all documents and
// idempotency caches are dropped and the cursor controller is reset.
func (s *Service) SessionCleanup() SessionCleanupResult {
	s.mu.Lock()
	result := SessionCleanupResult{RemovedDocuments: len(s.docs)}
	s.docs = make(map[string]*OverlayDocument)
	s.lastAck = make(map[string]ackRecord)
	s.commands = make(map[string]commandRecord)
	s.commandOrder = nil
	s.mu.Unlock()
	result.Cursor = s.cursor.CleanupSession()
	return result
}
