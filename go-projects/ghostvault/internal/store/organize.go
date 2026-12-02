package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/format"
	"github.com/jackc/pgx/v5"
)

type PathMove struct {
	From string
	To   string
}

type AppliedMove struct {
	From       string
	To         string
	DocumentID uuid.UUID
	VersionID  uuid.UUID
}

type OrganizeConflict struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Reason string `json:"reason"`
}

type OrganizeResult struct {
	Applied        int
	Moves          []AppliedMove
	ReindexPending int
}

func tempOrganizePath(docID uuid.UUID) string {
	return fmt.Sprintf(".__organize__/%s", docID.String())
}

func pathInFolder(path, folderPath string) bool {
	return path == folderPath || strings.HasPrefix(path, folderPath+"/")
}

func remapFolderPath(path, fromPrefix, toPrefix string) string {
	if path == fromPrefix {
		return toPrefix
	}
	return toPrefix + strings.TrimPrefix(path, fromPrefix)
}

// PlanDocumentPathPrefixRename expands a folder rename against an authoritative
// collection snapshot. Existing destination folders are rejected instead of
// merging two inferred folder trees.
func PlanDocumentPathPrefixRename(existingPaths map[string]struct{}, fromPrefix, toPrefix string) ([]PathMove, []OrganizeConflict) {
	if fromPrefix == toPrefix {
		return nil, nil
	}
	if strings.HasPrefix(toPrefix, fromPrefix+"/") {
		return nil, []OrganizeConflict{{From: fromPrefix, To: toPrefix, Reason: "target_inside_source"}}
	}

	moves := make([]PathMove, 0)
	for path := range existingPaths {
		if pathInFolder(path, fromPrefix) {
			moves = append(moves, PathMove{From: path, To: remapFolderPath(path, fromPrefix, toPrefix)})
		}
	}
	if len(moves) == 0 {
		return nil, []OrganizeConflict{{From: fromPrefix, To: toPrefix, Reason: "source_not_found"}}
	}

	for path := range existingPaths {
		if pathInFolder(path, toPrefix) && !pathInFolder(path, fromPrefix) {
			return nil, []OrganizeConflict{{From: fromPrefix, To: toPrefix, Reason: "target_exists"}}
		}
		if pathInFolder(toPrefix, path) && !pathInFolder(path, fromPrefix) {
			return nil, []OrganizeConflict{{From: fromPrefix, To: toPrefix, Reason: "target_exists"}}
		}
	}

	slices.SortFunc(moves, func(a, b PathMove) int {
		return strings.Compare(a.From, b.From)
	})
	if conflicts := ValidateOrganizeMoves(moves, existingPaths); len(conflicts) > 0 {
		return nil, conflicts
	}
	return moves, nil
}

func lockCollectionPathMutations(ctx context.Context, tx pgx.Tx, collectionID uuid.UUID) error {
	// Every path creator/mover takes this transaction-scoped lock. Hash
	// collisions only serialize unrelated collections; they cannot corrupt data.
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1::text, 0))`, collectionID)
	return err
}

func listActiveDocumentPathsTx(ctx context.Context, tx pgx.Tx, tenantID, collectionID uuid.UUID) (map[string]struct{}, error) {
	rows, err := tx.Query(ctx, `
		SELECT path
		FROM documents
		WHERE tenant_id = $1 AND collection_id = $2
		  AND deleted_at IS NULL
		  AND (expires_at IS NULL OR expires_at > now())
		FOR UPDATE
	`, tenantID, collectionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]struct{})
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, err
		}
		out[path] = struct{}{}
	}
	return out, rows.Err()
}

// canonicalMIME strips parameters and case so a stored
// "Text/Markdown; charset=utf-8" compares equal to the extension default
// "text/markdown".
func canonicalMIME(m string) string {
	return strings.ToLower(strings.TrimSpace(strings.SplitN(m, ";", 2)[0]))
}

// MoveIndexInfo is the indexing-relevant state of the current version of a
// document that is about to be moved.
type MoveIndexInfo struct {
	HasVersion    bool
	ContentFormat string
	MimeType      string
	IsEncrypted   bool
}

// MoveReindexPlan is what a single path move must do to the current version.
type MoveReindexPlan struct {
	// RewriteFormat: realign content_format/mime_type to the new extension.
	RewriteFormat bool
	ContentFormat string
	MimeType      string
	// Reindex: the move changes how the bytes are extracted or chunked, so the
	// stored chunks and embeddings are stale.
	Reindex bool
}

// PlanMoveReindex decides whether moving from → to changes the effective
// (content_format, mime_type) of the current version.
//
// A path is not an input to indexing: chunks and chunk_embeddings key off
// version_id, IndexVersion reads only blob bytes + mime_type + content_format,
// and search resolves documents.path by JOIN at query time. So a move that
// leaves the pair unchanged needs no reindex at all — re-embedding untouched
// bytes only burns quota and stalls the client behind waitForIndexingIdle.
func PlanMoveReindex(from, to string, cur MoveIndexInfo) MoveReindexPlan {
	if !cur.HasVersion {
		return MoveReindexPlan{}
	}
	// Binary is assigned by content sniffing, never by extension, and binary
	// versions are never extracted, chunked, or embedded.
	if format.ContentFormat(cur.ContentFormat) == format.FormatBinary {
		return MoveReindexPlan{}
	}

	fromExt := format.ExtensionFromPath(from)
	toExt := format.ExtensionFromPath(to)
	if fromExt == toExt {
		return MoveReindexPlan{}
	}

	// The stored pair must itself be what the OLD extension implies. When it is
	// not (explicit ?content_format= at ingest, password-book MIMEs, entries
	// with no extension at all), the extension is not authoritative for this
	// version and a rename must not overwrite a deliberate choice.
	fromCF, fromMIME := format.FromExtension(fromExt)
	if string(fromCF) != cur.ContentFormat || canonicalMIME(fromMIME) != canonicalMIME(cur.MimeType) {
		return MoveReindexPlan{}
	}

	cf, mime := format.FromExtension(toExt)
	if string(cf) == cur.ContentFormat && canonicalMIME(mime) == canonicalMIME(cur.MimeType) {
		// e.g. note.md → note.markdown: both are (markdown, text/markdown).
		return MoveReindexPlan{}
	}

	return MoveReindexPlan{
		RewriteFormat: true,
		ContentFormat: string(cf),
		MimeType:      mime,
		// Encrypted versions are never extracted or chunked — IndexVersion only
		// deletes chunks and marks them ready — so a job would be busywork.
		Reindex: !cur.IsEncrypted,
	}
}

// ValidateOrganizeMoves checks path rules and target occupancy without writing.
func ValidateOrganizeMoves(moves []PathMove, existingPaths map[string]struct{}) []OrganizeConflict {
	fromSet := make(map[string]struct{}, len(moves))
	toSet := make(map[string]struct{}, len(moves))
	var conflicts []OrganizeConflict

	for _, m := range moves {
		if m.From == m.To {
			continue
		}
		if m.From == "" || m.To == "" {
			conflicts = append(conflicts, OrganizeConflict{From: m.From, To: m.To, Reason: "empty_path"})
			continue
		}
		if _, dup := fromSet[m.From]; dup {
			conflicts = append(conflicts, OrganizeConflict{From: m.From, To: m.To, Reason: "duplicate_from"})
			continue
		}
		fromSet[m.From] = struct{}{}
		if _, dup := toSet[m.To]; dup {
			conflicts = append(conflicts, OrganizeConflict{From: m.From, To: m.To, Reason: "duplicate_to"})
			continue
		}
		toSet[m.To] = struct{}{}
	}

	for _, m := range moves {
		if m.From == m.To {
			continue
		}
		if _, ok := existingPaths[m.From]; !ok {
			conflicts = append(conflicts, OrganizeConflict{From: m.From, To: m.To, Reason: "source_not_found"})
		}
		if _, occupied := existingPaths[m.To]; occupied {
			if _, vacating := fromSet[m.To]; !vacating {
				conflicts = append(conflicts, OrganizeConflict{From: m.From, To: m.To, Reason: "target_exists"})
			}
		}
	}
	return conflicts
}

// BulkMoveDocumentPaths renames document paths. A pure move does not reindex —
// see PlanMoveReindex — so a job is enqueued only when the new extension implies
// a different (content_format, mime_type).
func (s *Store) BulkMoveDocumentPaths(ctx context.Context, tenantID, collectionID uuid.UUID, moves []PathMove) (*OrganizeResult, error) {
	if len(moves) == 0 {
		return &OrganizeResult{}, nil
	}

	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockCollectionPathMutations(ctx, tx, collectionID); err != nil {
		return nil, err
	}
	existingPaths, err := listActiveDocumentPathsTx(ctx, tx, tenantID, collectionID)
	if err != nil {
		return nil, err
	}
	if conflicts := ValidateOrganizeMoves(moves, existingPaths); len(conflicts) > 0 {
		return nil, &OrganizeConflictError{Conflicts: conflicts}
	}

	result, err := applyDocumentPathMovesTx(ctx, tx, tenantID, collectionID, moves)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return result, nil
}

// RenameDocumentPathPrefix atomically renames every active document below an
// inferred folder prefix and returns the exact moves that were committed.
func (s *Store) RenameDocumentPathPrefix(ctx context.Context, tenantID, collectionID uuid.UUID, fromPrefix, toPrefix string) (*OrganizeResult, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockCollectionPathMutations(ctx, tx, collectionID); err != nil {
		return nil, err
	}
	existingPaths, err := listActiveDocumentPathsTx(ctx, tx, tenantID, collectionID)
	if err != nil {
		return nil, err
	}
	moves, conflicts := PlanDocumentPathPrefixRename(existingPaths, fromPrefix, toPrefix)
	if len(conflicts) > 0 {
		return nil, &OrganizeConflictError{Conflicts: conflicts}
	}
	result, err := applyDocumentPathMovesTx(ctx, tx, tenantID, collectionID, moves)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return result, nil
}

func applyDocumentPathMovesTx(ctx context.Context, tx pgx.Tx, tenantID, collectionID uuid.UUID, moves []PathMove) (*OrganizeResult, error) {
	type pending struct {
		docID     uuid.UUID
		versionID uuid.UUID
		from      string
		to        string
	}
	var pendingMoves []pending

	for _, m := range moves {
		if m.From == m.To {
			continue
		}
		var docID uuid.UUID
		var versionID *uuid.UUID
		err := tx.QueryRow(ctx, `
			SELECT id, current_version_id
			FROM documents
			WHERE tenant_id = $1 AND collection_id = $2 AND path = $3 AND deleted_at IS NULL
		`, tenantID, collectionID, m.From).Scan(&docID, &versionID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, &OrganizeConflictError{Conflicts: []OrganizeConflict{{From: m.From, To: m.To, Reason: "source_not_found"}}}
			}
			return nil, err
		}
		tmp := tempOrganizePath(docID)
		tag, err := tx.Exec(ctx, `
			UPDATE documents SET path = $1 WHERE id = $2 AND tenant_id = $3 AND deleted_at IS NULL
		`, tmp, docID, tenantID)
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() == 0 {
			return nil, ErrNotFound
		}
		var vid uuid.UUID
		if versionID != nil {
			vid = *versionID
		}
		pendingMoves = append(pendingMoves, pending{docID: docID, versionID: vid, from: m.From, to: m.To})
	}

	result := &OrganizeResult{}
	for _, p := range pendingMoves {
		// UNIQUE (collection_id, path) includes soft-deleted and expired rows.
		if _, err := tx.Exec(ctx, `
			DELETE FROM documents
			WHERE tenant_id = $1 AND collection_id = $2 AND path = $3 AND id <> $4
			  AND (deleted_at IS NOT NULL OR (expires_at IS NOT NULL AND expires_at <= now()))
		`, tenantID, collectionID, p.to, p.docID); err != nil {
			return nil, err
		}
		tag, err := tx.Exec(ctx, `
			UPDATE documents SET path = $1 WHERE id = $2 AND tenant_id = $3 AND deleted_at IS NULL
		`, p.to, p.docID, tenantID)
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() == 0 {
			return nil, ErrNotFound
		}
		applied := AppliedMove{From: p.from, To: p.to, DocumentID: p.docID}
		if p.versionID != uuid.Nil {
			applied.VersionID = p.versionID
			cur := MoveIndexInfo{HasVersion: true}
			if err := tx.QueryRow(ctx, `
				SELECT content_format, mime_type, is_encrypted
				FROM document_versions
				WHERE id = $1 AND tenant_id = $2
			`, p.versionID, tenantID).Scan(&cur.ContentFormat, &cur.MimeType, &cur.IsEncrypted); err != nil {
				return nil, err
			}
			plan := PlanMoveReindex(p.from, p.to, cur)
			if plan.RewriteFormat {
				// Realign mime/content_format when the path extension changes so
				// rename (abc → abc.md) indexes and serves as markdown.
				if _, err := tx.Exec(ctx, `
					UPDATE document_versions
					SET content_format = $1, mime_type = $2
					WHERE id = $3 AND tenant_id = $4
				`, plan.ContentFormat, plan.MimeType, p.versionID, tenantID); err != nil {
					return nil, err
				}
			}
			if plan.Reindex {
				// status is flipped ONLY alongside a real job: a version left
				// 'pending' with nothing queued stays pending forever, which
				// makes ?wait=true block for the full wait_timeout and inflates
				// versions_pending in collection stats.
				if _, err := tx.Exec(ctx, `
					UPDATE document_versions SET status = 'pending', error = NULL WHERE id = $1 AND tenant_id = $2
				`, p.versionID, tenantID); err != nil {
					return nil, err
				}
				// Do not stack a second job on a version that already has one
				// queued (cf. EnqueueReindex). Deliberately narrower than
				// reindex.go: a 'running' job read the version row before this
				// tx and would write back chunks for the OLD content_format, so
				// a format change must still queue a fresh job behind it.
				if _, err := tx.Exec(ctx, `
					INSERT INTO index_jobs (version_id, tenant_id)
					SELECT $1, $2
					WHERE NOT EXISTS (
						SELECT 1 FROM index_jobs j
						WHERE j.version_id = $1 AND j.status = 'pending'
					)
				`, p.versionID, tenantID); err != nil {
					return nil, err
				}
				result.ReindexPending++
			}
		}
		result.Moves = append(result.Moves, applied)
		result.Applied++
	}

	return result, nil
}

// MoveIndexInfoForPaths returns the indexing-relevant state of the current
// version behind each path. Paths with no live document, or with no current
// version, are absent from the map (their zero MoveIndexInfo plans no reindex).
func (s *Store) MoveIndexInfoForPaths(ctx context.Context, tenantID, collectionID uuid.UUID, paths []string) (map[string]MoveIndexInfo, error) {
	out := make(map[string]MoveIndexInfo, len(paths))
	if len(paths) == 0 {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT d.path, v.content_format, v.mime_type, v.is_encrypted
		FROM documents d
		JOIN document_versions v ON v.id = d.current_version_id
		WHERE d.tenant_id = $1 AND d.collection_id = $2
		  AND d.deleted_at IS NULL
		  AND (d.expires_at IS NULL OR d.expires_at > now())
		  AND d.path = ANY($3)
	`, tenantID, collectionID, paths)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var path string
		info := MoveIndexInfo{HasVersion: true}
		if err := rows.Scan(&path, &info.ContentFormat, &info.MimeType, &info.IsEncrypted); err != nil {
			return nil, err
		}
		out[path] = info
	}
	return out, rows.Err()
}

type OrganizeConflictError struct {
	Conflicts []OrganizeConflict
}

func (e *OrganizeConflictError) Error() string {
	return fmt.Sprintf("organize: %d conflict(s)", len(e.Conflicts))
}
