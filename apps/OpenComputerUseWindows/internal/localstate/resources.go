package localstate

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

const (
	uriScheme         = "ocu://"
	uriTasks          = "ocu://tasks"
	uriTasksPrefix    = "ocu://tasks/"
	defaultTasksMime  = "application/json"
	defaultNoteMime   = "text/markdown"
	encryptionMissing = "notes encryption is enabled but no Encryptor is configured"
)

type parsedResourceURI struct {
	Raw      string
	Kind     string
	ID       string
	Writable bool
	Derived  bool
}

func parseResourceURI(raw string) (parsedResourceURI, error) {
	if raw == "" || !strings.HasPrefix(raw, uriScheme) {
		return parsedResourceURI{}, invalidURIf("%q must start with %q", raw, uriScheme)
	}
	rest := raw[len(uriScheme):]
	switch {
	case rest == "tasks":
		return parsedResourceURI{Raw: raw, Kind: ResourceKindTasks, Writable: true}, nil
	case strings.HasPrefix(rest, "tasks/"):
		id := rest[len("tasks/"):]
		if !validResourceID(id) {
			return parsedResourceURI{}, invalidURIf("%q has an invalid task id", raw)
		}
		return parsedResourceURI{Raw: raw, Kind: ResourceKindTask, ID: id, Writable: true}, nil
	case strings.HasPrefix(rest, "notes/"):
		id := rest[len("notes/"):]
		if !validResourceID(id) {
			return parsedResourceURI{}, invalidURIf("%q has an invalid note id", raw)
		}
		return parsedResourceURI{Raw: raw, Kind: ResourceKindNote, ID: id, Writable: true}, nil
	case strings.HasPrefix(rest, "sessions/"):
		parts := strings.Split(rest, "/")
		if len(parts) != 3 || parts[0] != "sessions" {
			return parsedResourceURI{}, invalidURIf("%q must be ocu://sessions/{id}/summary or ocu://sessions/{id}/journal", raw)
		}
		id := parts[1]
		if !validResourceID(id) {
			return parsedResourceURI{}, invalidURIf("%q has an invalid session id", raw)
		}
		switch parts[2] {
		case "summary":
			return parsedResourceURI{Raw: raw, Kind: ResourceKindSessionSummary, ID: id, Writable: false, Derived: true}, nil
		case "journal":
			return parsedResourceURI{Raw: raw, Kind: ResourceKindSessionJournal, ID: id, Writable: false, Derived: true}, nil
		default:
			return parsedResourceURI{}, invalidURIf("%q has an unsupported session resource", raw)
		}
	default:
		return parsedResourceURI{}, invalidURIf("%q is not a supported resource URI", raw)
	}
}

// ValidateResourceURI validates a local resource URI strictly. Only the
// documented ocu://tasks, ocu://tasks/{id}, ocu://notes/{id},
// ocu://sessions/{id}/summary, and ocu://sessions/{id}/journal forms are
// accepted; path traversal, percent-encoding, query strings, fragments, and
// arbitrary schemes/paths are rejected.
func ValidateResourceURI(raw string) error {
	_, err := parseResourceURI(raw)
	return err
}

func cloneResource(in Resource) Resource {
	out := in
	if in.Content != nil {
		out.Content = append([]byte(nil), in.Content...)
	}
	return out
}

func (s *FileStore) materializeResourceLocked(res Resource) (Resource, error) {
	out := cloneResource(res)
	if !res.Encrypted {
		return out, nil
	}
	if s.opts.Encryptor == nil {
		return Resource{}, fmt.Errorf("%w: resource %s is encrypted but no encryptor is configured", ErrEncryptionUnavailable, res.URI)
	}
	plain, err := s.opts.Encryptor.Decrypt(out.Content)
	if err != nil {
		return Resource{}, fmt.Errorf("%w: decrypt resource %s: %v", ErrEncryptionUnavailable, res.URI, err)
	}
	out.Content = append([]byte(nil), plain...)
	out.SizeBytes = int64(len(plain))
	return out, nil
}

// ReadResource reads a stored task/note or a derived session/tasks resource.
// Reading never injects content into any model context; callers decide.
// Encrypted resources are decrypted with the configured Encryptor and returned
// with Encrypted=true so callers can still tell the content is encrypted at
// rest; if no Encryptor is configured ReadResource returns
// ErrEncryptionUnavailable rather than exposing ciphertext or failing open.
func (s *FileStore) ReadResource(ctx context.Context, uri string) (Resource, error) {
	if err := checkCtx(ctx); err != nil {
		return Resource{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Resource{}, ErrClosed
	}
	parsed, err := parseResourceURI(uri)
	if err != nil {
		return Resource{}, err
	}
	now := s.nowUs()
	switch parsed.Kind {
	case ResourceKindSessionSummary, ResourceKindSessionJournal:
		return s.derivedSessionResourceLocked(parsed, now)
	case ResourceKindTasks:
		if res, ok := s.state.Resources[parsed.Raw]; ok {
			return s.materializeResourceLocked(res)
		}
		return s.derivedTasksListLocked(now)
	default:
		res, ok := s.state.Resources[parsed.Raw]
		if !ok {
			return Resource{}, fmt.Errorf("%w: resource %s", ErrNotFound, parsed.Raw)
		}
		return s.materializeResourceLocked(res)
	}
}

// WriteResource creates or replaces a task/note resource. Task/note resources
// are the only writable URIs; session resources are read-only. Content is
// limited to MaxResourceBytes and total stored resources to
// MaxTotalResourceBytes. When Options.NotesEncrypted is true, notes require a
// configured Encryptor and are never stored as plaintext.
func (s *FileStore) WriteResource(ctx context.Context, input ResourceInput) (Resource, error) {
	if err := checkCtx(ctx); err != nil {
		return Resource{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Resource{}, ErrClosed
	}
	parsed, err := parseResourceURI(input.URI)
	if err != nil {
		return Resource{}, err
	}
	if !parsed.Writable {
		return Resource{}, fmt.Errorf("%w: resource %s", ErrReadOnly, input.URI)
	}
	mime := strings.TrimSpace(input.Mime)
	if mime == "" {
		if parsed.Kind == ResourceKindNote {
			mime = defaultNoteMime
		} else {
			mime = defaultTasksMime
		}
	}
	if len(mime) > maxMimeBytes || strings.IndexFunc(mime, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		return Resource{}, invalidf("resource.mime is invalid")
	}
	if len(input.Content) > s.opts.MaxResourceBytes {
		return Resource{}, tooLargef("resource content is %d bytes (limit %d)", len(input.Content), s.opts.MaxResourceBytes)
	}
	stored := append([]byte(nil), input.Content...)
	encrypted := false
	if parsed.Kind == ResourceKindNote && s.opts.NotesEncrypted {
		if s.opts.Encryptor == nil {
			return Resource{}, fmt.Errorf("%w: %s", ErrEncryptionUnavailable, encryptionMissing)
		}
		out, encErr := s.opts.Encryptor.Encrypt(stored)
		if encErr != nil {
			return Resource{}, fmt.Errorf("%w: encrypt note %s: %v", ErrEncryptionUnavailable, parsed.Raw, encErr)
		}
		if len(out) == 0 {
			return Resource{}, fmt.Errorf("%w: encryptor returned empty ciphertext", ErrEncryptionUnavailable)
		}
		stored = out
		encrypted = true
	}

	var total int64
	for uri, existing := range s.state.Resources {
		if uri == parsed.Raw {
			continue
		}
		total += int64(len(existing.Content))
	}
	total += int64(len(stored))
	if total > int64(s.opts.MaxTotalResourceBytes) {
		return Resource{}, fmt.Errorf("%w: total resources would be %d bytes (limit %d)", ErrQuotaExceeded, total, s.opts.MaxTotalResourceBytes)
	}

	now := s.nowUs()
	res := Resource{
		URI:         parsed.Raw,
		Kind:        parsed.Kind,
		Mime:        mime,
		Content:     stored,
		SizeBytes:   int64(len(stored)),
		Version:     1,
		CreatedAtUs: now,
		UpdatedAtUs: now,
		Encrypted:   encrypted,
	}
	if old, ok := s.state.Resources[parsed.Raw]; ok {
		res.Version = old.Version + 1
		if res.Version <= 1 {
			res.Version = 1
		}
		if old.CreatedAtUs != 0 {
			res.CreatedAtUs = old.CreatedAtUs
		}
	}
	if err := s.commitLocked(opResourcePut, res); err != nil {
		return Resource{}, err
	}
	if err := s.maybeCompactLocked(); err != nil {
		return Resource{}, err
	}
	return cloneResource(res), nil
}

// DeleteResource removes a stored task/note resource.
func (s *FileStore) DeleteResource(ctx context.Context, uri string) error {
	if err := checkCtx(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	parsed, err := parseResourceURI(uri)
	if err != nil {
		return err
	}
	if !parsed.Writable {
		return fmt.Errorf("%w: resource %s", ErrReadOnly, uri)
	}
	if _, ok := s.state.Resources[parsed.Raw]; !ok {
		return fmt.Errorf("%w: resource %s", ErrNotFound, parsed.Raw)
	}
	if err := s.commitLocked(opResourceDelete, uriPayload{URI: parsed.Raw}); err != nil {
		return err
	}
	if err := s.maybeCompactLocked(); err != nil {
		return err
	}
	return nil
}

// ListResources returns stored resource metadata (Content nil) sorted by URI.
// If prefix is non-empty it must start with "ocu://" and results are filtered
// by URI prefix.
func (s *FileStore) ListResources(ctx context.Context, prefix string) ([]Resource, error) {
	if err := checkCtx(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	if prefix != "" {
		if !strings.HasPrefix(prefix, uriScheme) || strings.IndexFunc(prefix, func(r rune) bool { return r < 0x20 || r == 0x7f || r == '\\' }) >= 0 {
			return nil, invalidURIf("resource prefix %q is invalid", prefix)
		}
	}
	out := make([]Resource, 0, len(s.state.Resources))
	for uri, res := range s.state.Resources {
		if prefix != "" && !strings.HasPrefix(uri, prefix) {
			continue
		}
		meta := res
		meta.Content = nil
		out = append(out, meta)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].URI < out[j].URI })
	return out, nil
}

func (s *FileStore) derivedSessionResourceLocked(parsed parsedResourceURI, nowUs int64) (Resource, error) {
	sess, ok := s.state.Sessions[parsed.ID]
	if !ok {
		return Resource{}, fmt.Errorf("%w: session %q", ErrNotFound, parsed.ID)
	}
	var payload any
	switch parsed.Kind {
	case ResourceKindSessionSummary:
		metadata := any(map[string]any{})
		if sess.MetadataJSON != "" {
			if v, err := decodeJSONValue([]byte(sess.MetadataJSON)); err == nil {
				metadata = v
			}
		}
		actionCounts := map[string]int{}
		checkpoints := 0
		for _, act := range s.state.Actions {
			if act.SessionID == sess.ID {
				actionCounts[act.Status]++
			}
		}
		checkpoints = len(s.state.Checkpoints[sess.ID])
		payload = map[string]any{
			"id":              sess.ID,
			"startedAtUs":     sess.StartedAtUs,
			"endedAtUs":       sess.EndedAtUs,
			"epoch":           sess.Epoch,
			"lastRevision":    sess.LastRevision,
			"phase":           sess.Phase,
			"endedReason":     sess.EndedReason,
			"metadata":        metadata,
			"actionCounts":    actionCounts,
			"checkpointCount": checkpoints,
		}
	case ResourceKindSessionJournal:
		actions := make([]Action, 0)
		for _, act := range s.state.Actions {
			if act.SessionID == sess.ID {
				actions = append(actions, act)
			}
		}
		sortActions(actions)
		entries := make([]map[string]any, 0, len(actions))
		for _, act := range actions {
			entry := map[string]any{
				"id":                  act.ID,
				"sessionId":           act.SessionID,
				"type":                act.Type,
				"status":              act.Status,
				"delivery":            act.Delivery,
				"revision":            act.Revision,
				"createdAtUs":         act.CreatedAtUs,
				"errorCode":           act.ErrorCode,
				"errorDetailRedacted": act.ErrorDetailRedacted,
			}
			if act.StreamID != "" {
				entry["streamId"] = act.StreamID
			}
			if act.Seq != 0 {
				entry["seq"] = act.Seq
			}
			if act.CommandID != "" {
				entry["commandId"] = act.CommandID
			}
			if act.TargetDigest != "" {
				entry["targetDigest"] = act.TargetDigest
			}
			if act.TargetSummary != "" {
				entry["targetSummary"] = act.TargetSummary
			}
			if act.StartedAtUs != 0 {
				entry["startedAtUs"] = act.StartedAtUs
			}
			if act.FinishedAtUs != 0 {
				entry["finishedAtUs"] = act.FinishedAtUs
			}
			if act.ConsentID != "" {
				entry["consentId"] = act.ConsentID
			}
			entries = append(entries, entry)
		}
		payload = map[string]any{
			"sessionId": sess.ID,
			"epoch":     sess.Epoch,
			"revision":  sess.LastRevision,
			"actions":   entries,
		}
	default:
		return Resource{}, invalidURIf("unsupported derived resource %q", parsed.Raw)
	}
	content, err := json.Marshal(payload)
	if err != nil {
		return Resource{}, fmt.Errorf("localstate: marshal derived resource: %w", err)
	}
	if len(content) > s.opts.MaxResourceBytes {
		return Resource{}, tooLargef("derived resource %s is %d bytes (limit %d)", parsed.Raw, len(content), s.opts.MaxResourceBytes)
	}
	return Resource{
		URI:         parsed.Raw,
		Kind:        parsed.Kind,
		Mime:        defaultTasksMime,
		Content:     content,
		SizeBytes:   int64(len(content)),
		Version:     sess.LastRevision,
		CreatedAtUs: sess.StartedAtUs,
		UpdatedAtUs: nowUs,
		Encrypted:   false,
	}, nil
}

func (s *FileStore) derivedTasksListLocked(nowUs int64) (Resource, error) {
	type item struct {
		URI         string `json:"uri"`
		Kind        string `json:"kind"`
		Mime        string `json:"mime"`
		SizeBytes   int64  `json:"sizeBytes"`
		Version     int64  `json:"version"`
		CreatedAtUs int64  `json:"createdAtUs"`
		UpdatedAtUs int64  `json:"updatedAtUs"`
	}
	items := make([]item, 0)
	for uri, res := range s.state.Resources {
		if !strings.HasPrefix(uri, uriTasksPrefix) {
			continue
		}
		items = append(items, item{
			URI:         res.URI,
			Kind:        res.Kind,
			Mime:        res.Mime,
			SizeBytes:   res.SizeBytes,
			Version:     res.Version,
			CreatedAtUs: res.CreatedAtUs,
			UpdatedAtUs: res.UpdatedAtUs,
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].URI < items[j].URI })
	content, err := json.Marshal(items)
	if err != nil {
		return Resource{}, fmt.Errorf("localstate: marshal tasks list: %w", err)
	}
	return Resource{
		URI:         uriTasks,
		Kind:        ResourceKindTasks,
		Mime:        defaultTasksMime,
		Content:     content,
		SizeBytes:   int64(len(content)),
		Version:     1,
		CreatedAtUs: nowUs,
		UpdatedAtUs: nowUs,
		Encrypted:   false,
	}, nil
}
