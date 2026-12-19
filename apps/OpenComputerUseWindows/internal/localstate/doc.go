// Package localstate implements the MD-5 local state, recovery, task
// resource, configuration, and diagnostics foundations for the realtime
// runtime (docs/design-docs/skydive-realtime/07-state-and-observability.md
// §2.2–2.6 and 14-requirements-priorities.md MD-5).
//
// # Store abstraction and storage choice
//
// All persistence goes through the Store interface. The shipped
// implementation (FileStore, opened with Open) is a crash-safe, stdlib-only
// file-backed store: an atomically replaced snapshot (temp file + fsync +
// rename), an append-only checksummed NDJSON journal, schema metadata with a
// migrations list, and quarantine backups for corrupt files. This deliberately
// avoids adding a SQLite driver (no modernc.org/sqlite dependency is present
// in go.mod and this package must not edit go.mod). The logical record model
// and the Store interface map directly onto the SQLite tables described in
// 07-state-and-observability.md §2.2; a SQLite-backed Store can be added later
// behind the same interface and the same schema/migration versioning without
// changing callers. Until then, this is a file store, not SQLite, and callers
// must not assume SQLite features (WAL, SQL queries, row-level locking).
//
// # Synchronous writes and crash safety
//
// Every mutation is appended to journal.ndjson and fsynced before the
// in-memory state is updated. Snapshot compaction writes a checksummed
// envelope to a temp file in the same directory, fsyncs it, atomically renames
// it over snapshot.json, and then resets the journal. On Open the snapshot is
// checksum-validated, the journal is replayed with per-entry CRC and strict
// sequence checks, and damaged files are renamed into quarantine/ (never
// deleted). If only the valid prefix of a journal is readable, that prefix is
// applied and the complete original journal is preserved in quarantine.
//
// # Privacy invariants
//
// The models intentionally have no fields for raw action parameters, typed
// text, set_value contents, target secrets, consent nonces, or approval
// artifacts. Metadata and checkpoint payloads are JSON objects that are
// recursively sanitized (sensitive keys are replaced with "[redacted]" and
// secret-looking key/value patterns are masked) before they are persisted.
// Recovery never re-runs or auto-replays actions and never auto-resumes media.
//
// # Permissions
//
// The data directory is created with 0700 and files with 0600 permissions on
// a best-effort basis (os.Chmod is advisory on Windows). An owner.json file is
// written with the process id and removed on Close on a best-effort basis; it
// is not a lock and does not enforce single-process access.
package localstate
