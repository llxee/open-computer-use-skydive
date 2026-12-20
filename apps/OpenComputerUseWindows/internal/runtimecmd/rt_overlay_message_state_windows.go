//go:build windows

package runtimecmd

import (
	"sync"
	"time"
)

const (
	overlayMessageMaxIDChars                   = 64
	overlayMessageMinRevision            int64 = 1
	overlayMessageMaxRevision            int64 = 1_000_000
	overlayMessageMaxIdempotencyKeyChars       = 64
	overlayMessageMaxTrackedIDs                = 32
	overlayMessageMaxIdempotencyKeys           = 64
	overlayMessageIdempotencyTTL               = 10 * time.Minute
)

type rtOverlayRevisionEntry struct {
	revision  int64
	digest    string
	delivered int64
}

type rtOverlayIdempotencyEntry struct {
	digest    string
	result    map[string]any
	expiresAt time.Time
}

// rtOverlayMessageState holds the turn/session-scoped overlay message
// revision table and idempotency cache. It stores only bounded metadata and
// canonical digests, never message text or graphics bodies. Its own mutex
// serializes overlay.show decisions and commits without holding the session
// lock across UI sends.
type rtOverlayMessageState struct {
	mu               sync.Mutex
	now              func() time.Time
	revisions        map[string]*rtOverlayRevisionEntry
	revisionOrder    []string
	idempotency      map[string]*rtOverlayIdempotencyEntry
	idempotencyOrder []string
}

func newRTOverlayMessageState() *rtOverlayMessageState {
	return &rtOverlayMessageState{
		revisions:   map[string]*rtOverlayRevisionEntry{},
		idempotency: map[string]*rtOverlayIdempotencyEntry{},
	}
}

func (st *rtOverlayMessageState) currentTimeLocked() time.Time {
	if st.now != nil {
		return st.now()
	}
	return time.Now()
}

func (st *rtOverlayMessageState) reset() {
	if st == nil {
		return
	}
	st.mu.Lock()
	st.revisions = map[string]*rtOverlayRevisionEntry{}
	st.revisionOrder = nil
	st.idempotency = map[string]*rtOverlayIdempotencyEntry{}
	st.idempotencyOrder = nil
	st.mu.Unlock()
}

func removeOrderedKey(order []string, key string) []string {
	for i, item := range order {
		if item == key {
			return append(order[:i], order[i+1:]...)
		}
	}
	return order
}

func (st *rtOverlayMessageState) lookupIdempotencyLocked(key string, now time.Time) *rtOverlayIdempotencyEntry {
	if st.idempotency == nil {
		return nil
	}
	entry, ok := st.idempotency[key]
	if !ok {
		return nil
	}
	if !now.Before(entry.expiresAt) {
		delete(st.idempotency, key)
		st.idempotencyOrder = removeOrderedKey(st.idempotencyOrder, key)
		return nil
	}
	return entry
}

func (s *rtSession) resetOverlayMessageStateLocked() {
	if s.overlayMsg != nil {
		s.overlayMsg.reset()
	}
}

func (st *rtOverlayMessageState) setRevisionLocked(id string, entry *rtOverlayRevisionEntry) {
	if st.revisions == nil {
		st.revisions = map[string]*rtOverlayRevisionEntry{}
	}
	if _, exists := st.revisions[id]; !exists {
		st.revisionOrder = append(st.revisionOrder, id)
		for len(st.revisionOrder) > overlayMessageMaxTrackedIDs {
			oldest := st.revisionOrder[0]
			st.revisionOrder = st.revisionOrder[1:]
			delete(st.revisions, oldest)
		}
	}
	st.revisions[id] = entry
}

func (st *rtOverlayMessageState) storeIdempotencyLocked(key string, entry *rtOverlayIdempotencyEntry) {
	if st.idempotency == nil {
		st.idempotency = map[string]*rtOverlayIdempotencyEntry{}
	}
	if _, exists := st.idempotency[key]; exists {
		st.idempotencyOrder = removeOrderedKey(st.idempotencyOrder, key)
	}
	st.idempotency[key] = entry
	st.idempotencyOrder = append(st.idempotencyOrder, key)
	for len(st.idempotencyOrder) > overlayMessageMaxIdempotencyKeys {
		oldest := st.idempotencyOrder[0]
		st.idempotencyOrder = st.idempotencyOrder[1:]
		delete(st.idempotency, oldest)
	}
}
