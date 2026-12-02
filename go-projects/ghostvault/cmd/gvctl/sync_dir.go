package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

const syncListLimit = 1000

type syncFile struct {
	relPath    string
	remotePath string
	localPath  string
}

type syncCollection struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type syncSummary struct {
	Collection    string `json:"collection"`
	Prefix        string `json:"prefix"`
	Files         int    `json:"files"`
	UploadPlanned int    `json:"upload_planned,omitempty"`
	Uploaded      int    `json:"uploaded,omitempty"`
	Deleted       int    `json:"deleted"`
	DryRun        bool   `json:"dry_run"`
}

func (c *cli) syncDir(args []string) error {
	if len(args) < 3 {
		return fmt.Errorf("usage: sync-dir <tenant-id> <collection> <source-dir> -prefix <managed-prefix> [-create-collection] [-prune] [-wait] [-dry-run]")
	}
	tenantID, collectionRef, sourceDir := args[0], args[1], args[2]
	fs := flag.NewFlagSet("sync-dir", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	prefixArg := fs.String("prefix", "", "managed remote path prefix")
	createCollection := fs.Bool("create-collection", false, "create a missing collection")
	prune := fs.Bool("prune", false, "delete stale documents under the managed prefix")
	wait := fs.Bool("wait", false, "wait for indexing and require ready status")
	dryRun := fs.Bool("dry-run", false, "show changes without mutating GhostVault")
	if err := fs.Parse(args[3:]); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}

	prefix, err := cleanManagedPrefix(*prefixArg)
	if err != nil {
		return err
	}
	files, err := collectSyncFiles(sourceDir, prefix)
	if err != nil {
		return err
	}

	collection, err := c.resolveSyncCollection(tenantID, collectionRef, *createCollection, *dryRun)
	if err != nil {
		return err
	}
	if collection.ID == "" {
		// A dry run may plan creation, but it cannot inspect or mutate a collection
		// that does not exist yet.
		print(syncSummary{Collection: collection.Name, Prefix: prefix, Files: len(files), UploadPlanned: len(files), DryRun: true})
		return nil
	}

	existing, err := c.listSyncPaths(tenantID, collection.ID, prefix)
	if err != nil {
		return err
	}
	if *prune && len(existing) >= syncListLimit {
		return fmt.Errorf("refusing to prune: document listing reached the %d-item ceiling and may be truncated", syncListLimit)
	}

	desired := make(map[string]struct{}, len(files))
	for _, file := range files {
		desired[file.remotePath] = struct{}{}
	}
	stale := make([]string, 0)
	for _, remotePath := range existing {
		if _, ok := desired[remotePath]; !ok {
			stale = append(stale, remotePath)
		}
	}
	sort.Strings(stale)

	summary := syncSummary{
		Collection: collection.ID,
		Prefix:     prefix,
		Files:      len(files),
		Uploaded:   len(files),
		DryRun:     *dryRun,
	}
	if *dryRun {
		summary.UploadPlanned = len(files)
		summary.Uploaded = 0
	}
	if *prune {
		summary.Deleted = len(stale)
	}
	if *dryRun {
		print(summary)
		return nil
	}

	for _, file := range files {
		if err := c.uploadSyncFile(tenantID, collection.ID, file, *wait); err != nil {
			return fmt.Errorf("upload %q: %w", file.remotePath, err)
		}
	}
	if *prune {
		for _, remotePath := range stale {
			if err := c.deleteSyncPath(tenantID, collection.ID, prefix, remotePath); err != nil {
				return fmt.Errorf("delete %q: %w", remotePath, err)
			}
		}
	}
	print(summary)
	return nil
}

func cleanManagedPrefix(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("-prefix is required")
	}
	if strings.Contains(raw, "\\") || strings.HasPrefix(raw, "/") {
		return "", fmt.Errorf("managed prefix must be a relative POSIX path")
	}
	trimmed := strings.Trim(raw, "/")
	if trimmed == "" || trimmed == "." {
		return "", fmt.Errorf("managed prefix must be non-root")
	}
	if path.Clean(trimmed) != trimmed || strings.Contains(trimmed, "..") {
		return "", fmt.Errorf("managed prefix must be clean and cannot contain '..'")
	}
	for _, segment := range strings.Split(trimmed, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return "", fmt.Errorf("managed prefix must be clean and cannot contain traversal")
		}
	}
	return trimmed, nil
}

func collectSyncFiles(sourceDir, prefix string) ([]syncFile, error) {
	rootInfo, err := os.Lstat(sourceDir)
	if err != nil {
		return nil, fmt.Errorf("inspect source directory: %w", err)
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		return nil, fmt.Errorf("source must be a real directory, not a symlink or special file")
	}
	root, err := filepath.Abs(sourceDir)
	if err != nil {
		return nil, fmt.Errorf("resolve source directory: %w", err)
	}
	files := make([]syncFile, 0)
	err = filepath.WalkDir(root, func(localPath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if localPath == root {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink is not allowed: %s", localPath)
		}
		if entry.IsDir() {
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("special file is not allowed: %s", localPath)
		}
		rel, err := filepath.Rel(root, localPath)
		if err != nil {
			return err
		}
		if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return fmt.Errorf("file escapes source directory: %s", localPath)
		}
		rel = filepath.ToSlash(rel)
		if path.Clean(rel) != rel || strings.HasPrefix(rel, "../") || strings.Contains(rel, "..") || strings.Contains(rel, "\\") {
			return fmt.Errorf("invalid relative path: %s", rel)
		}
		files = append(files, syncFile{
			relPath:    rel,
			remotePath: prefix + "/" + rel,
			localPath:  localPath,
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk source directory: %w", err)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].relPath < files[j].relPath })
	return files, nil
}

func (c *cli) resolveSyncCollection(tenantID, ref string, create, dryRun bool) (syncCollection, error) {
	collections, err := c.listSyncCollections(tenantID)
	if err != nil {
		return syncCollection{}, err
	}
	for _, collection := range collections {
		if collection.ID == ref {
			return collection, nil
		}
	}
	for _, collection := range collections {
		if collection.Name == ref {
			return collection, nil
		}
	}
	if !create {
		return syncCollection{}, fmt.Errorf("collection %q not found (use -create-collection to create it)", ref)
	}
	if dryRun {
		return syncCollection{Name: ref}, nil
	}

	collection, status, err := c.createSyncCollection(tenantID, ref)
	if err == nil {
		return collection, nil
	}
	if status != http.StatusConflict {
		return syncCollection{}, err
	}
	collections, listErr := c.listSyncCollections(tenantID)
	if listErr != nil {
		return syncCollection{}, fmt.Errorf("collection create conflicted and relist failed: %w", listErr)
	}
	for _, candidate := range collections {
		if candidate.ID == ref {
			return candidate, nil
		}
	}
	for _, candidate := range collections {
		if candidate.Name == ref {
			return candidate, nil
		}
	}
	return syncCollection{}, fmt.Errorf("collection create conflicted but exact collection %q was not found after one relist", ref)
}

func (c *cli) listSyncCollections(tenantID string) ([]syncCollection, error) {
	var payload struct {
		Collections []syncCollection `json:"collections"`
	}
	if err := c.requestJSON(http.MethodGet, "/v1/tenants/"+url.PathEscape(tenantID)+"/collections", nil, &payload); err != nil {
		return nil, fmt.Errorf("list collections: %w", err)
	}
	for _, collection := range payload.Collections {
		if collection.ID == "" || collection.Name == "" {
			return nil, fmt.Errorf("list collections: malformed response: collection id and name are required")
		}
	}
	return payload.Collections, nil
}

func (c *cli) createSyncCollection(tenantID, name string) (syncCollection, int, error) {
	resp, err := c.do(http.MethodPost, "/v1/tenants/"+url.PathEscape(tenantID)+"/collections", map[string]any{"name": name})
	if err != nil {
		return syncCollection{}, 0, err
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return syncCollection{}, resp.StatusCode, readErr
	}
	if resp.StatusCode/100 != 2 {
		return syncCollection{}, resp.StatusCode, httpResponseError(resp.StatusCode, body)
	}
	var collection syncCollection
	if err := json.Unmarshal(body, &collection); err != nil || collection.ID == "" || collection.Name == "" {
		return syncCollection{}, resp.StatusCode, fmt.Errorf("create collection: malformed response")
	}
	return collection, resp.StatusCode, nil
}

func (c *cli) listSyncPaths(tenantID, collectionID, prefix string) ([]string, error) {
	query := url.Values{"prefix": {prefix + "/"}, "limit": {fmt.Sprint(syncListLimit)}}
	endpoint := "/v1/tenants/" + url.PathEscape(tenantID) + "/collections/" + url.PathEscape(collectionID) + "/list?" + query.Encode()
	var payload struct {
		Documents []struct {
			Path string `json:"Path"`
		} `json:"documents"`
	}
	if err := c.requestJSON(http.MethodGet, endpoint, nil, &payload); err != nil {
		return nil, fmt.Errorf("list managed documents: %w", err)
	}
	paths := make([]string, 0, len(payload.Documents))
	managedRoot := prefix + "/"
	for _, document := range payload.Documents {
		if document.Path == "" {
			return nil, fmt.Errorf("list managed documents: malformed response: document path is required")
		}
		if !strings.HasPrefix(document.Path, managedRoot) {
			return nil, fmt.Errorf("list managed documents returned path outside prefix: %q", document.Path)
		}
		paths = append(paths, document.Path)
	}
	sort.Strings(paths)
	return paths, nil
}

func (c *cli) uploadSyncFile(tenantID, collectionID string, file syncFile, wait bool) error {
	data, err := os.ReadFile(file.localPath)
	if err != nil {
		return err
	}
	query := url.Values{}
	if wait {
		query.Set("wait", "true")
	}
	endpoint := "/v1/tenants/" + url.PathEscape(tenantID) + "/collections/" + url.PathEscape(collectionID) + "/paths/" + escapeRemotePath(file.remotePath) + "?" + query.Encode()
	var payload struct {
		Status string `json:"status"`
	}
	if err := c.requestJSON(http.MethodPost, endpoint, data, &payload); err != nil {
		return err
	}
	if wait && payload.Status != "ready" {
		if payload.Status == "" {
			return fmt.Errorf("malformed response: status is required with -wait")
		}
		return fmt.Errorf("index status is %q, want ready", payload.Status)
	}
	return nil
}

func (c *cli) deleteSyncPath(tenantID, collectionID, prefix, remotePath string) error {
	if !strings.HasPrefix(remotePath, prefix+"/") {
		return fmt.Errorf("refusing to delete path outside managed prefix")
	}
	endpoint := "/v1/tenants/" + url.PathEscape(tenantID) + "/collections/" + url.PathEscape(collectionID) + "/paths/" + escapeRemotePath(remotePath)
	resp, err := c.do(http.MethodDelete, endpoint, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return readErr
	}
	if resp.StatusCode/100 != 2 {
		return httpResponseError(resp.StatusCode, body)
	}
	return nil
}

func escapeRemotePath(remotePath string) string {
	segments := strings.Split(remotePath, "/")
	for i := range segments {
		segments[i] = url.PathEscape(segments[i])
	}
	return strings.Join(segments, "/")
}

func (c *cli) requestJSON(method, endpoint string, body, target any) error {
	resp, err := c.do(method, endpoint, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return httpResponseError(resp.StatusCode, responseBody)
	}
	if len(responseBody) == 0 {
		return errors.New("malformed response: empty body")
	}
	if err := json.Unmarshal(responseBody, target); err != nil {
		return fmt.Errorf("malformed response: %w", err)
	}
	return nil
}

func httpResponseError(status int, body []byte) error {
	message := strings.TrimSpace(string(body))
	if len(message) > 512 {
		message = message[:512] + "..."
	}
	return fmt.Errorf("http %d: %s", status, message)
}
