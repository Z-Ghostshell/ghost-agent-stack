package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/auth"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/crypto"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/extract"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/format"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/store"
)

const (
	maxIngestBytes           = 64 << 20
	encryptionPasswordHeader = "X-Vault-Encryption-Password"
)

func (s *Server) handlePutDocument(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	cid, err := uuid.Parse(chi.URLParam(r, "collectionID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	path := docPathFromURL(r)
	if path == "" {
		writeProblem(w, http.StatusBadRequest, "bad_request", "path is required")
		return
	}
	if !validatePath(path) {
		writeProblem(w, http.StatusBadRequest, "bad_path", "path must be POSIX, no leading slash, no '..'")
		return
	}
	coll, err := s.Store.GetCollection(r.Context(), tid, cid)
	if err != nil {
		writeErr(w, err)
		return
	}

	importEncrypted := r.URL.Query().Get("import_encrypted") == "true"
	importOpaque := r.URL.Query().Get("import_opaque_encrypted") == "true"
	encrypt := r.URL.Query().Get("encrypt") == "true"
	password := strings.TrimSpace(r.Header.Get(encryptionPasswordHeader))

	if (importEncrypted && encrypt) || (importOpaque && (importEncrypted || encrypt)) {
		writeProblem(w, http.StatusBadRequest, "bad_request", "encryption modes are mutually exclusive")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxIngestBytes)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		writeProblem(w, http.StatusRequestEntityTooLarge, "too_large", err.Error())
		return
	}

	mime := r.URL.Query().Get("mime")
	if mime == "" {
		mime = r.Header.Get("Content-Type")
	}
	mime = strings.SplitN(mime, ";", 2)[0]
	mime = strings.TrimSpace(mime)

	contentFormatOverride := r.URL.Query().Get("content_format")
	cf, resolvedMIME, err := format.Resolve(mime, format.ExtensionFromPath(path), contentFormatOverride)
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	mime = resolvedMIME

	var metadata map[string]any
	if md := r.URL.Query().Get("metadata"); md != "" {
		if err := json.Unmarshal([]byte(md), &metadata); err != nil {
			writeProblem(w, http.StatusBadRequest, "bad_request", "invalid metadata JSON")
			return
		}
	}

	isEncrypted := false
	imported := false
	blobData := data

	if path == sharingKeysPath && !importOpaque {
		writeProblem(w, http.StatusBadRequest, "bad_request", "sharing keys require opaque encrypted import")
		return
	}
	if importOpaque {
		if err := validateOpaqueSharingImport(path, mime, contentFormatOverride, tid, cid, data, metadata); err != nil {
			writeProblem(w, http.StatusBadRequest, "invalid_encryption_metadata", "invalid encrypted sharing key record")
			return
		}
		isEncrypted = true
		imported = true
	} else if importEncrypted {
		if err := validateImportEncryptedRequest(mime, contentFormatOverride, metadata); err != nil {
			switch {
			case errors.Is(err, errInvalidEncryptionMetadata):
				writeProblem(w, http.StatusBadRequest, "invalid_encryption_metadata", err.Error())
			default:
				writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
			}
			return
		}
		isEncrypted = true
		imported = true
	} else if encrypt {
		if password == "" {
			writeProblem(w, http.StatusBadRequest, "password_required", "X-Vault-Encryption-Password header is required when encrypt=true")
			return
		}
		if err := crypto.ValidatePassword(password); err != nil {
			if errors.Is(err, crypto.ErrPasswordTooShort) {
				writeProblem(w, http.StatusBadRequest, "password_too_short", err.Error())
				return
			}
			writeProblem(w, http.StatusBadRequest, "password_required", err.Error())
			return
		}
	} else {
		// Sniff the bytes: a file declared (or defaulted) as text may actually be
		// binary (e.g. a .png uploaded with no Content-Type resolves to text/plain).
		// Such files are stored as retrievable blobs but never indexed — reclassify
		// as FormatBinary so the indexer short-circuits and search excludes them.
		if contentFormatOverride == "" && cf != format.FormatBinary && format.IsBinary(data) {
			cf = format.FormatBinary
		}
		if cf != format.FormatBinary {
			if mime == "application/pdf" && !s.Index.Extract.HasPDFTools() {
				writeProblem(w, http.StatusServiceUnavailable, "extract_unavailable", "PDF extraction requires pdftotext and pdfinfo on the server")
				return
			}
			if !s.Index.Extract.Supports(mime) {
				writeProblem(w, http.StatusUnsupportedMediaType, "unsupported_mime", mime)
				return
			}
		}
	}

	if encrypt {
		res, err := crypto.EncryptNote(data, password)
		if err != nil {
			writeCryptoErr(w, err)
			return
		}
		blobData = res.Ciphertext
		if metadata == nil {
			metadata = map[string]any{}
		}
		for k, v := range crypto.EnvelopeToMetadata(res.Envelope) {
			metadata[k] = v
		}
		isEncrypted = true
	}

	t, err := s.Store.GetTenant(r.Context(), tid)
	if err != nil {
		writeErr(w, err)
		return
	}
	rel, sha, size, err := s.Blob.Write(tid, blobData)
	if err != nil {
		writeErr(w, err)
		return
	}

	p, _ := auth.PrincipalFrom(r.Context())
	if p == nil || p.UserID == uuid.Nil {
		writeProblem(w, http.StatusForbidden, "forbidden", "no acting user")
		return
	}

	expiresAt, fromPolicy, perr := resolveExpiresAt(r.URL.Query().Get("expires_at"), coll.ForgetPolicy)
	if perr != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", perr.Error())
		return
	}

	res, err := s.Store.UpsertDocumentVersion(r.Context(), store.CreateVersionInput{
		TenantID:            tid,
		CollectionID:        cid,
		Path:                path,
		ContentSHA256:       sha,
		SizeBytes:           size,
		MimeType:            mime,
		ContentFormat:       string(cf),
		BlobPath:            rel,
		Metadata:            metadata,
		CreatedBy:           p.UserID,
		QuotaBytes:          t.QuotaBytes,
		ExpiresAt:           expiresAt,
		ExpiresAtFromPolicy: fromPolicy,
		IsEncrypted:         isEncrypted,
	})
	if err != nil {
		writeErr(w, err)
		return
	}

	if isEncrypted && res.Created {
		_ = s.Store.DeleteAllChunksForDocument(r.Context(), res.Document.ID)
	}

	_ = s.Store.MarkDraftOpsStaleForPath(r.Context(), tid, cid, path)

	wait := r.URL.Query().Get("wait") == "true"
	status := res.Version.Status

	if wait {
		st, werr := s.Index.Wait(r.Context(), res.Version.ID, s.Cfg.Worker.WaitTimeout)
		if werr == nil {
			status = st
		}
	}

	auditMeta := map[string]any{
		"version_id": res.Version.ID,
		"sha256":     sha,
		"size":       size,
	}
	if isEncrypted {
		auditMeta["encrypted"] = true
	}
	if imported {
		auditMeta["imported"] = true
	}
	s.Store.AuditEvent(r.Context(), &tid, &p.UserID, "document.write", path, auditMeta)

	code := http.StatusAccepted
	if status == store.VersionReady {
		code = http.StatusOK
	}
	writeJSON(w, code, map[string]any{
		"document": res.Document,
		"version":  res.Version,
		"created":  res.Created,
		"status":   status,
	})
}

func (s *Server) handleGetDocument(w http.ResponseWriter, r *http.Request) {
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
	if doc.CurrentVersionID == nil {
		writeProblem(w, http.StatusNotFound, "no_version", "document has no current version")
		return
	}
	v, err := s.Store.GetVersion(r.Context(), tid, *doc.CurrentVersionID)
	if err != nil {
		writeErr(w, err)
		return
	}
	tenant, err := s.Store.GetTenant(r.Context(), tid)
	if err != nil || tenant.DeletedAt != nil {
		writeProblem(w, http.StatusNotFound, "not_found", "tenant unavailable")
		return
	}
	mode := r.URL.Query().Get("content")
	password := strings.TrimSpace(r.Header.Get(encryptionPasswordHeader))

	switch mode {
	case "raw":
		data, err := s.Blob.Read(v.BlobPath)
		if err != nil {
			writeErr(w, err)
			return
		}
		contentType := v.MimeType
		if v.IsEncrypted {
			contentType = "application/octet-stream"
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("X-Vault-Version-Id", v.ID.String())
		w.Header().Set("X-Vault-Sha256", v.ContentSHA256)
		_, _ = w.Write(data)
	case "text":
		if path == sharingKeysPath || v.MimeType == mimeSharingKeys {
			writeProblem(w, http.StatusForbidden, "secure_action_required", "sharing keys cannot be decrypted by Vault")
			return
		}
		data, err := s.Blob.Read(v.BlobPath)
		if err != nil {
			writeErr(w, err)
			return
		}
		if v.IsEncrypted {
			if password == "" {
				writeProblem(w, http.StatusUnauthorized, "unlock_required", "password required for encrypted document")
				return
			}
			env, err := crypto.EnvelopeFromMetadata(v.Metadata)
			if err != nil {
				writeProblem(w, http.StatusInternalServerError, "internal_error", "invalid encryption metadata")
				return
			}
			plain, err := crypto.DecryptNote(data, env, password)
			if err != nil {
				writeCryptoErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"document": doc,
				"version":  v,
				"text":     string(plain),
			})
			return
		}
		res, err := s.Index.Extract.Extract(data, v.MimeType)
		if err != nil && !errors.Is(err, extract.ErrUnsupportedMime) {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"document": doc, "version": v, "text": res.Text, "language": res.Language})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"document": doc, "version": v, "tenant_incarnation_id": tenant.IncarnationID})
	}
}

var errInvalidEncryptionMetadata = errors.New("metadata must contain a valid encryption envelope")

func validateImportEncryptedRequest(mime, contentFormat string, metadata map[string]any) error {
	if strings.TrimSpace(mime) == "" {
		return errors.New("mime is required when import_encrypted=true")
	}
	if strings.TrimSpace(contentFormat) == "" {
		return errors.New("content_format is required when import_encrypted=true")
	}
	if metadata == nil {
		return errInvalidEncryptionMetadata
	}
	if _, err := crypto.EnvelopeFromMetadata(metadata); err != nil {
		return errInvalidEncryptionMetadata
	}
	return nil
}

func writeCryptoErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, crypto.ErrPasswordTooShort):
		writeProblem(w, http.StatusBadRequest, "password_too_short", err.Error())
	case errors.Is(err, crypto.ErrPasswordRequired):
		writeProblem(w, http.StatusBadRequest, "password_required", err.Error())
	case errors.Is(err, crypto.ErrWrongPassword):
		writeProblem(w, http.StatusUnauthorized, "wrong_password", err.Error())
	default:
		writeProblem(w, http.StatusInternalServerError, "internal_error", err.Error())
	}
}
