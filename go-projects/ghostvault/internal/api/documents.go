package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/auth"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/format"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/store"
)

func (s *Server) handleDeleteDocument(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	cid, err := uuid.Parse(chi.URLParam(r, "collectionID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	path := docPathFromURL(r)
	doc, err := s.Store.GetDocumentByPath(r.Context(), tid, cid, path)
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.Store.SoftDeleteDocument(r.Context(), tid, doc.ID); err != nil {
		writeErr(w, err)
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	var uid *uuid.UUID
	if p != nil {
		u := p.UserID
		uid = &u
	}
	s.Store.AuditEvent(r.Context(), &tid, uid, "document.delete", path, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListVersions(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	cid, err := uuid.Parse(chi.URLParam(r, "collectionID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	path := docPathFromURL(r)
	doc, err := s.Store.GetDocumentByPath(r.Context(), tid, cid, path)
	if err != nil {
		writeErr(w, err)
		return
	}
	versions, err := s.Store.ListVersions(r.Context(), tid, doc.ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"document": doc, "versions": versions})
}

const (
	defaultListLimit = 200
	maxListLimit     = 1000
)

// parseListLimit reads the optional ?limit= query value for document listing.
// Absent, malformed, or non-positive values fall back to defaultListLimit;
// larger values clamp to maxListLimit. Clamping here (rather than letting the
// store see an out-of-range value) matters because Store.ListDocuments treats
// limit > maxListLimit as defaultListLimit — a silent downgrade that would make
// ?limit=5000 quieter *and* smaller than ?limit=1000.
func parseListLimit(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultListLimit
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return defaultListLimit
	}
	if n > maxListLimit {
		return maxListLimit
	}
	return n
}

func (s *Server) handleListDocuments(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	cid, err := uuid.Parse(chi.URLParam(r, "collectionID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	prefix := r.URL.Query().Get("prefix")
	docs, err := s.Store.ListDocuments(r.Context(), tid, cid, prefix, parseListLimit(r.URL.Query().Get("limit")))
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("X-Result-Limit-Reached", strconv.FormatBool(len(docs) == maxListLimit))
	writeJSON(w, http.StatusOK, map[string]any{"documents": docs})
}

// maxBulkReadBytes caps the aggregate body size of a bulk read. Bodies are
// accumulated in memory before being written, so without a ceiling a collection
// of large documents would let one request balloon the server's heap.
const maxBulkReadBytes = 8 << 20

// Reasons a bulk read omits a document body.
const (
	omitEncrypted = "encrypted"
	omitBinary    = "binary"
	omitSizeLimit = "size_limit"
)

// bulkOmitReason decides whether a version's body may be returned in a bulk
// read, given the bytes already accumulated. Returns "" when the body should be
// included.
func bulkOmitReason(isEncrypted bool, contentFormat string, size, accumulated int64) string {
	switch {
	case isEncrypted:
		// Meaningless to the caller: the server does not hold the key.
		return omitEncrypted
	case contentFormat == string(format.FormatBinary):
		// Not representable as a JSON string.
		return omitBinary
	case accumulated+size > maxBulkReadBytes:
		return omitSizeLimit
	default:
		return ""
	}
}

// BulkDocument is one entry of a bulk read response. Body is omitted for
// encrypted and binary documents: the former is meaningless without a key the
// server does not hold, and the latter is not representable as a JSON string.
type BulkDocument struct {
	Path          string     `json:"path"`
	VersionID     *uuid.UUID `json:"version_id,omitempty"`
	MimeType      string     `json:"mime_type,omitempty"`
	ContentFormat string     `json:"content_format,omitempty"`
	IsEncrypted   bool       `json:"is_encrypted"`
	SizeBytes     int64      `json:"size_bytes"`
	Body          string     `json:"body,omitempty"`
	// BodyOmitted explains why Body is absent, so a caller can distinguish
	// "empty document" from "not returned".
	BodyOmitted string `json:"body_omitted,omitempty"`
}

// handleBulkRead returns the stored bodies for every document under a prefix in
// one round trip. It exists because a flat client view of an N-document
// collection would otherwise need N+1 requests — prohibitive across a desktop
// app's IPC bridge. Bodies are returned verbatim (no extraction), so a caller
// gets exactly what it would have got from ?content=raw on each path.
func (s *Server) handleBulkRead(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	cid, err := uuid.Parse(chi.URLParam(r, "collectionID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	prefix := r.URL.Query().Get("prefix")
	rows, err := s.Store.ListDocuments(r.Context(), tid, cid, prefix, parseListLimit(r.URL.Query().Get("limit")))
	if err != nil {
		writeErr(w, err)
		return
	}

	out := make([]BulkDocument, 0, len(rows))
	var total int64
	truncated := false
	for _, row := range rows {
		item := BulkDocument{
			Path:        row.Path,
			VersionID:   row.CurrentVersionID,
			IsEncrypted: row.IsEncrypted,
		}
		if row.CurrentVersionID == nil {
			item.BodyOmitted = "no_version"
			out = append(out, item)
			continue
		}
		v, err := s.Store.GetVersion(r.Context(), tid, *row.CurrentVersionID)
		if err != nil {
			// A single unreadable version must not fail the whole listing.
			item.BodyOmitted = "version_unavailable"
			out = append(out, item)
			continue
		}
		item.MimeType = v.MimeType
		item.ContentFormat = v.ContentFormat
		item.SizeBytes = v.SizeBytes
		if reason := bulkOmitReason(v.IsEncrypted, v.ContentFormat, v.SizeBytes, total); reason != "" {
			item.BodyOmitted = reason
			if reason == omitSizeLimit {
				truncated = true
			}
		} else if data, rerr := s.Blob.Read(v.BlobPath); rerr != nil {
			item.BodyOmitted = "blob_unavailable"
		} else {
			item.Body = string(data)
			total += int64(len(data))
		}
		out = append(out, item)
	}

	writeJSON(w, http.StatusOK, map[string]any{"documents": out, "truncated": truncated})
}

func (s *Server) handleGetVersion(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	vid, err := uuid.Parse(chi.URLParam(r, "versionID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	v, err := s.Store.GetVersion(r.Context(), tid, vid)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleDeleteVersion(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	vid, err := uuid.Parse(chi.URLParam(r, "versionID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := s.Store.SoftDeleteVersion(r.Context(), tid, vid); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type updateExpiryByPrefixReq struct {
	Prefix    string `json:"prefix"`
	ExpiresAt string `json:"expires_at"`
}

func (s *Server) handleUpdateExpiryByPrefix(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	cid, err := uuid.Parse(chi.URLParam(r, "collectionID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if _, err := s.Store.GetCollection(r.Context(), tid, cid); err != nil {
		writeErr(w, err)
		return
	}
	var body updateExpiryByPrefixReq
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	prefix := strings.TrimSpace(body.Prefix)
	if prefix == "" {
		writeProblem(w, http.StatusBadRequest, "bad_request", "prefix is required")
		return
	}
	// Reject absolute / traversal prefixes the same way document paths are validated.
	if strings.HasPrefix(prefix, "/") || strings.Contains(prefix, "..") {
		writeProblem(w, http.StatusBadRequest, "bad_path", "prefix must be POSIX, no leading slash, no '..'")
		return
	}
	expiresAt, err := time.Parse(time.RFC3339, strings.TrimSpace(body.ExpiresAt))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", "expires_at must be RFC3339")
		return
	}
	n, err := s.Store.UpdateDocumentExpiryByPrefix(r.Context(), tid, cid, prefix, expiresAt.UTC())
	if err != nil {
		writeErr(w, err)
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	var uid *uuid.UUID
	if p != nil {
		u := p.UserID
		uid = &u
	}
	s.Store.AuditEvent(r.Context(), &tid, uid, "document.expiry_prefix", prefix, map[string]any{
		"updated":    n,
		"expires_at": expiresAt.UTC().Format(time.RFC3339),
	})
	writeJSON(w, http.StatusOK, map[string]any{"updated": n})
}

// resolveExpiresAt picks the effective document expiry for a write.
// Caller override wins. Otherwise, applies the collection's forget_policy if it
// is a ttl policy. Returns (expiresAt, fromPolicy, err) where fromPolicy=true
// signals the store should overwrite existing expires_at on upsert.
func resolveExpiresAt(rawQuery string, policyRaw []byte) (*time.Time, bool, error) {
	rawQuery = strings.TrimSpace(rawQuery)
	if rawQuery != "" {
		t, err := time.Parse(time.RFC3339, rawQuery)
		if err != nil {
			return nil, false, errors.New("expires_at must be RFC3339")
		}
		return &t, true, nil
	}
	if len(policyRaw) == 0 || string(policyRaw) == "null" {
		return nil, false, nil
	}
	var fp store.ForgetPolicy
	if err := json.Unmarshal(policyRaw, &fp); err != nil {
		return nil, false, nil
	}
	if fp.Kind != "ttl" || fp.TTLSeconds <= 0 {
		return nil, false, nil
	}
	t := time.Now().Add(time.Duration(fp.TTLSeconds) * time.Second)
	return &t, true, nil
}

func validatePath(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") {
		return false
	}
	if strings.Contains(p, "..") {
		return false
	}
	for _, c := range p {
		if c == 0 {
			return false
		}
	}
	return true
}
