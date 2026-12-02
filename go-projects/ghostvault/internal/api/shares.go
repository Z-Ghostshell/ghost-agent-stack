package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/auth"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/format"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/sharecode"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/sharetoken"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/store"
	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

type createShareRequest struct {
	DisplayName  string   `json:"display_name"`
	ShareType    string   `json:"share_type"`
	CollectionID string   `json:"collection_id"`
	Paths        []string `json:"paths"`
	FolderPrefix string   `json:"folder_prefix"`
	EntryPath    string   `json:"entry_path"`
	TTLDays      *int     `json:"ttl_days"`
	ShareToken   string   `json:"share_token"`
	AccessCode   *string  `json:"access_code"`
	OwnerHandle  string   `json:"owner_handle"`
}

func (s *Server) handleCreateShare(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	p, _ := auth.PrincipalFrom(r.Context())
	if p == nil || p.UserID == uuid.Nil {
		writeProblem(w, http.StatusForbidden, "forbidden", "no acting user")
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	var req createShareRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	req.DisplayName = strings.TrimSpace(req.DisplayName)
	if req.DisplayName == "" {
		writeProblem(w, http.StatusBadRequest, "bad_request", "display_name is required")
		return
	}
	ownerHandle := strings.ToLower(strings.TrimSpace(req.OwnerHandle))
	if ownerHandle == "" {
		writeProblem(w, http.StatusBadRequest, "bad_request", "owner_handle is required")
		return
	}
	cid, err := uuid.Parse(req.CollectionID)
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", "invalid collection_id")
		return
	}

	// A password book must never be published. Even though every secret in it is
	// ciphertext, the entry documents carry plaintext account names and URLs —
	// a complete map of where the user has accounts.
	if s.isPasswordBookCollection(r.Context(), tid, cid) {
		writeProblem(w, http.StatusForbidden, "forbidden", "password book collections cannot be shared")
		return
	}

	shareType := store.ShareType(strings.TrimSpace(req.ShareType))
	if shareType != store.ShareTypeSingleFile && shareType != store.ShareTypeHTMLPackage && shareType != store.ShareTypePhotoGallery {
		writeProblem(w, http.StatusBadRequest, "bad_request", "share_type must be single_file, html_package, or photo_gallery")
		return
	}

	var filesToSnapshot []snapshotTarget
	switch shareType {
	case store.ShareTypeSingleFile:
		filesToSnapshot, req.EntryPath, err = s.resolveSingleFileShare(r, tid, cid, req.Paths)
	case store.ShareTypeHTMLPackage:
		filesToSnapshot, req.EntryPath, err = s.resolveHTMLPackageShare(r, tid, cid, req.FolderPrefix, req.EntryPath, req.Paths)
	case store.ShareTypePhotoGallery:
		filesToSnapshot, err = s.resolvePhotoGalleryShare(r, tid, cid, req.FolderPrefix, req.EntryPath, req.Paths)
		req.EntryPath = ""
	}
	if err != nil {
		if errors.Is(err, errShareValidation) {
			writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		writeErr(w, err)
		return
	}

	var expiresAt *time.Time
	if req.TTLDays != nil && *req.TTLDays > 0 {
		t := time.Now().Add(time.Duration(*req.TTLDays) * 24 * time.Hour)
		expiresAt = &t
	}

	token, existingShare, err := s.resolveShareTokenForCreate(r.Context(), tid, p.UserID, ownerHandle, req.ShareToken)
	if err != nil {
		if errors.Is(err, errShareTokenTaken) {
			writeProblem(w, http.StatusConflict, "already_exists", "share token is already in use")
			return
		}
		if errors.Is(err, errShareTokenInvalid) || errors.Is(err, errShareTokenReserved) {
			writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		writeErr(w, err)
		return
	}

	shareID := uuid.New()
	if existingShare != nil {
		shareID = existingShare.ID
	}

	generationID := uuid.New()
	published := false
	defer func() {
		if !published {
			_ = s.Blob.RemoveShareGeneration(shareID, generationID)
		}
	}()
	fileInputs := make([]store.CreateShareFileInput, 0, len(filesToSnapshot))
	for ordinal, t := range filesToSnapshot {
		rel, size, err := s.Blob.CopyToShare(t.version.BlobPath, shareID, generationID, t.relPath)
		if err != nil {
			writeErr(w, err)
			return
		}
		fileInputs = append(fileInputs, store.CreateShareFileInput{
			Path:            t.relPath,
			SourceVersionID: t.version.ID,
			BlobPath:        rel,
			MimeType:        shareFileMIME(shareType, t.relPath, t.version.MimeType),
			SizeBytes:       size,
			Ordinal:         ordinal,
		})
	}

	sourcePath := resolveShareSourcePath(shareType, req.Paths, req.FolderPrefix)
	snapshotPaths := snapshotPathsFromFileInputs(fileInputs)

	if existingShare != nil {
		previousFiles, err := s.Store.ListShareFiles(r.Context(), shareID)
		if err != nil {
			writeErr(w, err)
			return
		}
		plainCode, codeHash, keepCode, clearCode, err := resolveAccessCodeForUpdate(req.AccessCode, existingShare.AccessCodeHash)
		if err != nil {
			writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		var codeHashPtr *string
		if !keepCode && !clearCode {
			codeHashPtr = &codeHash
		}
		share, err := s.Store.ReplaceShare(r.Context(), tid, shareID, p.UserID, store.ReplaceShareInput{
			CollectionID:    cid,
			ShareType:       shareType,
			DisplayName:     req.DisplayName,
			EntryPath:       req.EntryPath,
			SourcePath:      sourcePath,
			ExpiresAt:       expiresAt,
			AccessCodeHash:  codeHashPtr,
			ClearAccessCode: clearCode,
			Files:           fileInputs,
		})
		if err != nil {
			writeErr(w, err)
			return
		}
		published = true
		previousBlobPaths := make([]string, 0, len(previousFiles))
		for _, file := range previousFiles {
			previousBlobPaths = append(previousBlobPaths, file.BlobPath)
		}
		_ = s.Blob.RemoveShareBlobPaths(previousBlobPaths)
		resp := map[string]any{
			"share":   shareToJSON(share, snapshotPaths),
			"status":  store.ShareStatus(share),
			"updated": true,
		}
		if !keepCode && !clearCode {
			resp["access_code"] = plainCode
		} else {
			resp["access_code"] = ""
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}

	plainCode, codeHash, err := resolveAccessCode(req.AccessCode)
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}

	share, err := s.Store.CreateShare(r.Context(), store.CreateShareInput{
		ID:              shareID,
		TenantID:        tid,
		CollectionID:    cid,
		CreatedByUserID: p.UserID,
		OwnerHandle:     ownerHandle,
		ShareToken:      token,
		AccessCodeHash:  codeHash,
		ShareType:       shareType,
		DisplayName:     req.DisplayName,
		EntryPath:       req.EntryPath,
		SourcePath:      sourcePath,
		ExpiresAt:       expiresAt,
		Files:           fileInputs,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	published = true

	accessCodeOut := ""
	if plainCode != "" {
		accessCodeOut = plainCode
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"share":       shareToJSON(share, snapshotPaths),
		"access_code": accessCodeOut,
		"status":      store.ShareStatus(share),
		"updated":     false,
	})
}

func (s *Server) handleListShares(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	shares, err := s.Store.ListShares(r.Context(), tid)
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]map[string]any, 0, len(shares))
	for _, sh := range shares {
		files, err := s.Store.ListShareFiles(r.Context(), sh.ID)
		if err != nil {
			writeErr(w, err)
			return
		}
		snapshotPaths := make([]string, 0, len(files))
		for _, f := range files {
			snapshotPaths = append(snapshotPaths, f.Path)
		}
		out = append(out, shareToJSON(sh, snapshotPaths))
	}
	writeJSON(w, http.StatusOK, map[string]any{"shares": out})
}

func (s *Server) handleShareTokenAvailability(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	p, _ := auth.PrincipalFrom(r.Context())
	raw := strings.TrimSpace(r.URL.Query().Get("token"))
	ownerHandle := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("owner_handle")))
	token, reason := sharetoken.AvailabilityReason(raw)
	if reason != "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"token":     token,
			"available": false,
			"reason":    reason,
		})
		return
	}
	if ownerHandle == "" {
		writeProblem(w, http.StatusBadRequest, "bad_request", "owner_handle is required")
		return
	}
	existing, err := s.Store.GetShareByHandleToken(r.Context(), ownerHandle, token)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusOK, map[string]any{
				"token":     token,
				"available": true,
				"reason":    nil,
			})
			return
		}
		writeErr(w, err)
		return
	}
	if p != nil && p.UserID != uuid.Nil && existing.TenantID == tid && existing.CreatedByUserID == p.UserID {
		writeJSON(w, http.StatusOK, map[string]any{
			"token":     token,
			"available": true,
			"reason":    "owned",
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"token":     token,
		"available": false,
		"reason":    "taken",
	})
}

func (s *Server) handleRevokeShare(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	shareID, err := uuid.Parse(chi.URLParam(r, "shareID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := s.Store.RevokeShare(r.Context(), tid, shareID); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type updateOwnerHandleRequest struct {
	OldHandle string `json:"old_handle"`
	NewHandle string `json:"new_handle"`
}

func (s *Server) handleUpdateShareOwnerHandle(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	var req updateOwnerHandleRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	oldHandle := strings.ToLower(strings.TrimSpace(req.OldHandle))
	newHandle := strings.ToLower(strings.TrimSpace(req.NewHandle))
	if oldHandle == "" || newHandle == "" {
		writeProblem(w, http.StatusBadRequest, "bad_request", "old_handle and new_handle are required")
		return
	}
	if err := s.Store.UpdateOwnerHandle(r.Context(), tid, oldHandle, newHandle); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminGetShareFile(w http.ResponseWriter, r *http.Request) {
	handle := strings.ToLower(strings.TrimSpace(chi.URLParam(r, "handle")))
	token := chi.URLParam(r, "token")
	path := strings.TrimPrefix(chi.URLParam(r, "*"), "/")
	if path == "" {
		writeProblem(w, http.StatusBadRequest, "bad_request", "path is required")
		return
	}
	if !validatePath(path) {
		writeProblem(w, http.StatusBadRequest, "bad_path", "invalid path")
		return
	}
	var sh *store.Share
	var err error
	if handle != "" {
		sh, err = s.Store.GetShareByHandleToken(r.Context(), handle, token)
	} else {
		sh, err = s.Store.GetShareByToken(r.Context(), token)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	if !s.Store.IsShareAccessible(sh) {
		writeProblem(w, http.StatusNotFound, "not_found", "share not found")
		return
	}
	f, err := s.Store.GetShareFile(r.Context(), sh.ID, path)
	if err != nil {
		writeErr(w, err)
		return
	}
	data, err := s.Blob.Read(f.BlobPath)
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", f.MimeType)
	_, _ = w.Write(data)
}

var errShareValidation = errors.New("share validation failed")

const maxPhotoGallerySnapshotBytes int64 = 2 << 30

var (
	errShareTokenTaken    = errors.New("share token is already in use")
	errShareTokenInvalid  = sharetoken.ErrInvalidFormat
	errShareTokenReserved = sharetoken.ErrReserved
)

func resolveAccessCode(raw *string) (plain string, hash *string, err error) {
	if raw == nil {
		return "", nil, nil
	}
	trimmed := strings.TrimSpace(*raw)
	if trimmed == "" {
		return "", nil, nil
	}
	plain, h, err := sharecode.FromPlain(trimmed)
	if err != nil {
		return "", nil, err
	}
	return plain, &h, nil
}

func resolveAccessCodeForUpdate(raw *string, existingHash *string) (plain string, hash string, keepExisting bool, clearCode bool, err error) {
	if raw == nil {
		return "", "", true, false, nil
	}
	trimmed := strings.TrimSpace(*raw)
	if trimmed == "" {
		return "", "", false, true, nil
	}
	plain, hash, err = sharecode.FromPlain(trimmed)
	return plain, hash, false, false, err
}

func (s *Server) resolveShareTokenForCreate(ctx context.Context, tid, userID uuid.UUID, ownerHandle, raw string) (string, *store.Share, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		token, err := mintShareToken()
		return token, nil, err
	}
	token, reason := sharetoken.AvailabilityReason(raw)
	if reason == "invalid" {
		return "", nil, errShareTokenInvalid
	}
	if reason == "reserved" {
		return "", nil, errShareTokenReserved
	}
	existing, err := s.Store.GetShareByHandleToken(ctx, ownerHandle, token)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return token, nil, nil
		}
		return "", nil, err
	}
	if existing.TenantID != tid || existing.CreatedByUserID != userID {
		return "", nil, errShareTokenTaken
	}
	return token, existing, nil
}

type snapshotTarget struct {
	relPath string
	version *store.DocumentVersion
}

func (s *Server) resolveSingleFileShare(r *http.Request, tid, cid uuid.UUID, paths []string) ([]snapshotTarget, string, error) {
	if len(paths) != 1 {
		return nil, "", shareValidation("single_file requires exactly one path")
	}
	path := strings.TrimSpace(paths[0])
	if !validatePath(path) {
		return nil, "", shareValidation("invalid path")
	}
	doc, err := s.Store.GetDocumentByPath(r.Context(), tid, cid, path)
	if err != nil {
		return nil, "", err
	}
	if doc.CurrentVersionID == nil {
		return nil, "", shareValidation("document has no version")
	}
	v, err := s.Store.GetVersion(r.Context(), tid, *doc.CurrentVersionID)
	if err != nil {
		return nil, "", err
	}
	if !versionShareableForSnapshot(v) {
		return nil, "", shareValidation("document version is not ready")
	}
	if !isAllowedSingleFileMIME(path, v.MimeType) {
		return nil, "", shareValidation("single_file supports text/plain, .md, and .html only")
	}
	return []snapshotTarget{{relPath: path, version: v}}, path, nil
}

func (s *Server) resolvePhotoGalleryShare(r *http.Request, tid, cid uuid.UUID, folderPrefix, entryPath string, paths []string) ([]snapshotTarget, error) {
	folderPrefix = strings.TrimSpace(folderPrefix)
	folderPath := strings.TrimSuffix(folderPrefix, "/")
	if folderPath == "" {
		return nil, shareValidation("folder_prefix is required")
	}
	if !validateGalleryRelativePath(folderPath) {
		return nil, shareValidation("invalid folder_prefix")
	}
	folderPrefix = folderPath + "/"
	if strings.TrimSpace(entryPath) != "" {
		return nil, shareValidation("photo_gallery does not accept entry_path")
	}
	if len(paths) < 2 || len(paths) > 1000 {
		return nil, shareValidation("photo_gallery requires between 2 and 1000 paths")
	}

	seen := make(map[string]struct{}, len(paths))
	normalizedPaths := make([]string, 0, len(paths))
	for _, rawPath := range paths {
		relPath := strings.TrimSpace(rawPath)
		if !validateGalleryRelativePath(relPath) {
			return nil, shareValidation("invalid path in paths: " + relPath)
		}
		if _, ok := seen[relPath]; ok {
			return nil, shareValidation("duplicate path in paths: " + relPath)
		}
		seen[relPath] = struct{}{}
		if _, ok := expectedGalleryMIME(relPath); !ok {
			return nil, shareValidation("photo_gallery supports matching .png, .jpg/.jpeg, and .webp images only: " + relPath)
		}
		normalizedPaths = append(normalizedPaths, relPath)
	}

	targets := make([]snapshotTarget, 0, len(normalizedPaths))
	var totalSize int64
	for _, relPath := range normalizedPaths {
		doc, err := s.Store.GetDocumentByPath(r.Context(), tid, cid, folderPrefix+relPath)
		if err != nil {
			return nil, err
		}
		if doc.CurrentVersionID == nil {
			return nil, shareValidation("document has no version: " + relPath)
		}
		version, err := s.Store.GetVersion(r.Context(), tid, *doc.CurrentVersionID)
		if err != nil {
			return nil, err
		}
		if !versionShareableForSnapshot(version) {
			return nil, shareValidation("document version is not ready: " + relPath)
		}
		if version.IsEncrypted {
			return nil, shareValidation("encrypted images cannot be shared in a photo_gallery: " + relPath)
		}
		if !isCanonicalGalleryImage(relPath, version.MimeType) {
			return nil, shareValidation("photo_gallery supports matching .png, .jpg/.jpeg, and .webp images only: " + relPath)
		}
		totalSize, err = addGallerySnapshotSize(totalSize, version.SizeBytes)
		if err != nil {
			return nil, err
		}
		targets = append(targets, snapshotTarget{relPath: relPath, version: version})
	}
	return targets, nil
}

func addGallerySnapshotSize(total, size int64) (int64, error) {
	if size < 0 || total < 0 || size > maxPhotoGallerySnapshotBytes-total {
		return total, shareValidation("photo_gallery snapshot is limited to 2 GiB")
	}
	return total + size, nil
}

func validateGalleryRelativePath(path string) bool {
	if !validatePath(path) || strings.HasSuffix(path, "/") || strings.Contains(path, "\\") {
		return false
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

func expectedGalleryMIME(path string) (string, bool) {
	switch format.ExtensionFromPath(path) {
	case "png":
		return "image/png", true
	case "jpg", "jpeg":
		return "image/jpeg", true
	case "webp":
		return "image/webp", true
	default:
		return "", false
	}
}

func isCanonicalGalleryImage(path, mimeType string) bool {
	expected, ok := expectedGalleryMIME(path)
	if !ok {
		return false
	}
	actual := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	if actual == expected {
		return true
	}
	// Ingest without an image Content-Type stores .webp/.png/.jpg as
	// text/plain or octet-stream. Extension already matched.
	switch actual {
	case "", "application/octet-stream", "text/plain":
		return true
	default:
		return false
	}
}

func galleryShareMIME(path, stored string) string {
	if expected, ok := expectedGalleryMIME(path); ok {
		return expected
	}
	return stored
}

func shareFileMIME(shareType store.ShareType, path, stored string) string {
	if shareType == store.ShareTypePhotoGallery {
		return galleryShareMIME(path, stored)
	}
	return stored
}

func (s *Server) resolveHTMLPackageShare(r *http.Request, tid, cid uuid.UUID, folderPrefix, entryPath string, includePaths []string) ([]snapshotTarget, string, error) {
	folderPrefix = strings.TrimSpace(folderPrefix)
	if folderPrefix == "" || !validatePath(strings.TrimSuffix(folderPrefix, "/")) {
		return nil, "", shareValidation("folder_prefix is required")
	}
	if !strings.HasSuffix(folderPrefix, "/") {
		folderPrefix += "/"
	}
	entryPath = strings.TrimSpace(entryPath)
	if entryPath == "" {
		entryPath = "index.html"
	}
	if !validatePath(entryPath) {
		return nil, "", shareValidation("invalid entry_path")
	}

	includeSet, err := buildHTMLPackageIncludeSet(includePaths)
	if err != nil {
		return nil, "", err
	}
	if includeSet != nil && !includeSet[entryPath] {
		return nil, "", shareValidation("entry_path must be included in paths")
	}

	docs, err := s.Store.ListDocuments(r.Context(), tid, cid, folderPrefix, 1000)
	if err != nil {
		return nil, "", err
	}
	if len(docs) == 0 {
		return nil, "", shareValidation("no files under folder prefix")
	}

	var targets []snapshotTarget
	resolved := make(map[string]bool)
	for _, doc := range docs {
		if doc.CurrentVersionID == nil {
			continue
		}
		v, err := s.Store.GetVersion(r.Context(), tid, *doc.CurrentVersionID)
		if err != nil {
			return nil, "", err
		}
		if !versionShareableForSnapshot(v) {
			continue
		}
		rel := strings.TrimPrefix(doc.Path, folderPrefix)
		if includeSet != nil && !includeSet[rel] {
			continue
		}
		resolved[rel] = true
		targets = append(targets, snapshotTarget{relPath: rel, version: v})
	}

	for p := range includeSet {
		if !resolved[p] {
			return nil, "", shareValidation("path not found or not ready: " + p)
		}
	}

	if !resolved[entryPath] {
		return nil, "", shareValidation("html_package requires index.html under folder prefix")
	}
	return targets, entryPath, nil
}

// buildHTMLPackageIncludeSet normalizes optional relative paths for html_package shares.
// Returns nil when includePaths is empty (include all ready files under folder_prefix).
func buildHTMLPackageIncludeSet(includePaths []string) (map[string]bool, error) {
	if len(includePaths) == 0 {
		return nil, nil
	}
	set := make(map[string]bool, len(includePaths))
	for _, p := range includePaths {
		p = strings.TrimSpace(p)
		if p == "" {
			return nil, shareValidation("paths must not contain empty entries")
		}
		if !validatePath(p) {
			return nil, shareValidation("invalid path in paths: " + p)
		}
		set[p] = true
	}
	return set, nil
}

// versionShareableForSnapshot reports whether a stored version can be snapshotted
// into a share. Shares copy blobs; search-index readiness is not required.
func versionShareableForSnapshot(v *store.DocumentVersion) bool {
	switch v.Status {
	case store.VersionReady, store.VersionPending:
		return true
	case store.VersionFailed:
		return v.BlobPath != ""
	default:
		return false
	}
}

func isAllowedSingleFileMIME(path, mime string) bool {
	cf, _ := format.FromExtension(format.ExtensionFromPath(path))
	if cf == format.FormatPlain || cf == format.FormatMarkdown || cf == format.FormatHTML {
		return true
	}
	cf2 := format.FromMIME(mime)
	return cf2 == format.FormatPlain || cf2 == format.FormatMarkdown || cf2 == format.FormatHTML
}

func shareValidation(msg string) error {
	return errors.Join(errShareValidation, errors.New(msg))
}

// isPasswordBookCollection reports whether a collection holds a password book,
// identified by the presence of its keyring document. Detection is by content
// rather than by collection name so that a renamed book is still protected.
//
// On a lookup error this returns true: refusing to share is the safe failure,
// since the alternative is publishing credentials because a query timed out.
func (s *Server) isPasswordBookCollection(ctx context.Context, tid, cid uuid.UUID) bool {
	if _, err := s.Store.GetDocumentByPath(ctx, tid, cid, vaultcrypto.KeyringPath); err != nil {
		return !errors.Is(err, store.ErrNotFound)
	}
	return true
}

func shareToJSON(sh *store.Share, snapshotPaths []string) map[string]any {
	var sourcePath any
	if sh.SourcePath != nil {
		sourcePath = *sh.SourcePath
	}
	return map[string]any{
		"id":                   sh.ID.String(),
		"collection_id":        sh.CollectionID.String(),
		"owner_handle":         sh.OwnerHandle,
		"share_token":          sh.ShareToken,
		"share_type":           sh.ShareType,
		"display_name":         sh.DisplayName,
		"entry_path":           sh.EntryPath,
		"source_path":          sourcePath,
		"snapshot_paths":       snapshotPaths,
		"requires_access_code": store.ShareRequiresAccessCode(sh),
		"expires_at":           sh.ExpiresAt,
		"revoked_at":           sh.RevokedAt,
		"created_at":           sh.CreatedAt,
		"status":               store.ShareStatus(sh),
	}
}

func resolveShareSourcePath(shareType store.ShareType, paths []string, folderPrefix string) string {
	switch shareType {
	case store.ShareTypeSingleFile:
		if len(paths) == 1 {
			return strings.TrimSpace(paths[0])
		}
		return ""
	case store.ShareTypeHTMLPackage, store.ShareTypePhotoGallery:
		fp := strings.TrimSpace(folderPrefix)
		if fp == "" {
			return ""
		}
		if !strings.HasSuffix(fp, "/") {
			fp += "/"
		}
		return fp
	default:
		return ""
	}
}

func snapshotPathsFromFileInputs(files []store.CreateShareFileInput) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		out = append(out, f.Path)
	}
	return out
}

func mintShareToken() (string, error) {
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
