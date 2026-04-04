package artifact

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// FileChange describes a single file mutation for a programmatic commit.
type FileChange struct {
	Path    string `json:"path"`
	Content []byte `json:"content,omitempty"`
	Delete  bool   `json:"delete,omitempty"`
}

// TreeEntry represents a file in the repo at a given commit.
type TreeEntry struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Mode string `json:"mode"` // "file" or "dir"
}

// CommitInfo is the API-facing representation of a commit.
type CommitInfo struct {
	SHA       string    `json:"sha"`
	Message   string    `json:"message"`
	Author    string    `json:"author"`
	Timestamp time.Time `json:"timestamp"`
}

// CommitDetail extends CommitInfo with the list of changed files.
type CommitDetail struct {
	CommitInfo
	ChangedFiles []FileDiff `json:"changed_files"`
}

// FileDiff describes a single file difference between two commits.
type FileDiff struct {
	Path   string `json:"path"`
	Status string `json:"status"` // "added", "modified", "deleted"
	Patch  string `json:"patch,omitempty"`
}

// RepoStatus is a summary of a repo's current state.
type RepoStatus struct {
	HeadSHA    string    `json:"head_sha"`
	LastCommit time.Time `json:"last_commit"`
	FileCount  int       `json:"file_count"`
}

// RepoManager performs Git operations on bare repos via go-git.
type RepoManager struct {
	storage         *Storage
	reseedTemplates bool // when true, SeedTemplates replaces template bare repos from TEMPLATES_DIR
}

func NewRepoManager(storage *Storage, reseedTemplates bool) *RepoManager {
	return &RepoManager{storage: storage, reseedTemplates: reseedTemplates}
}

// InitFromTemplate creates a new bare repo by cloning the template bare repo.
// The resulting repo is made group-writable for the 'agents' group so that
// per-agent sandbox users in the devtools container can push to it.
func (rm *RepoManager) InitFromTemplate(repoID, templateName string) error {
	templatePath := rm.storage.TemplateRepoPath(templateName)
	if _, err := os.Stat(templatePath); err != nil {
		return fmt.Errorf("template repo %q not found: %w", templateName, err)
	}
	repoPath := rm.storage.RepoPath(repoID)
	if err := os.MkdirAll(filepath.Dir(repoPath), 0o755); err != nil {
		return fmt.Errorf("create parent dir: %w", err)
	}
	repo, err := git.PlainClone(repoPath, true, &git.CloneOptions{
		URL: templatePath,
	})
	if err != nil {
		return fmt.Errorf("clone template: %w", err)
	}
	if err := setSharedRepository(repo); err != nil {
		return fmt.Errorf("set shared config: %w", err)
	}
	if err := rm.storage.MakeGroupWritable(repoPath); err != nil {
		return fmt.Errorf("fix repo perms: %w", err)
	}
	return nil
}

// Status returns the current state of a repo.
func (rm *RepoManager) Status(repoID string) (*RepoStatus, error) {
	repo, err := rm.openRepo(repoID)
	if err != nil {
		return nil, err
	}
	head, err := repo.Head()
	if err != nil {
		return nil, fmt.Errorf("resolve HEAD: %w", err)
	}
	commit, err := repo.CommitObject(head.Hash())
	if err != nil {
		return nil, fmt.Errorf("read HEAD commit: %w", err)
	}
	tree, err := commit.Tree()
	if err != nil {
		return nil, fmt.Errorf("read tree: %w", err)
	}
	count := 0
	_ = tree.Files().ForEach(func(_ *object.File) error {
		count++
		return nil
	})
	return &RepoStatus{
		HeadSHA:    head.Hash().String(),
		LastCommit: commit.Author.When,
		FileCount:  count,
	}, nil
}

// GetTree returns all files at the given ref (default "HEAD").
func (rm *RepoManager) GetTree(repoID, ref string) ([]TreeEntry, error) {
	tree, err := rm.resolveTree(repoID, ref)
	if err != nil {
		return nil, err
	}
	var entries []TreeEntry
	_ = tree.Files().ForEach(func(f *object.File) error {
		entries = append(entries, TreeEntry{
			Path: f.Name,
			Size: f.Size,
			Mode: "file",
		})
		return nil
	})
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries, nil
}

// GetFile returns the content of a single file at the given ref.
func (rm *RepoManager) GetFile(repoID, path, ref string) ([]byte, string, error) {
	tree, err := rm.resolveTree(repoID, ref)
	if err != nil {
		return nil, "", err
	}
	f, err := tree.File(path)
	if err != nil {
		return nil, "", fmt.Errorf("file %q not found: %w", path, err)
	}
	reader, err := f.Reader()
	if err != nil {
		return nil, "", fmt.Errorf("read file: %w", err)
	}
	defer func() { _ = reader.Close() }()
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, "", fmt.Errorf("read content: %w", err)
	}
	mime := mimeFromPath(path)
	if !isTextContent(data) {
		if mime == "" {
			mime = "application/octet-stream"
		}
	} else if mime == "" {
		mime = "text/plain"
	}
	return data, mime, nil
}

// Log returns commit history, optionally filtered to commits that touched path.
func (rm *RepoManager) Log(repoID string, limit, offset int, path string) ([]CommitInfo, error) {
	repo, err := rm.openRepo(repoID)
	if err != nil {
		return nil, err
	}
	logOpts := &git.LogOptions{Order: git.LogOrderCommitterTime}
	if path != "" {
		logOpts.PathFilter = func(p string) bool { return p == path }
	}
	iter, err := repo.Log(logOpts)
	if err != nil {
		return nil, fmt.Errorf("git log: %w", err)
	}
	defer iter.Close()

	var commits []CommitInfo
	idx := 0
	err = iter.ForEach(func(c *object.Commit) error {
		if idx < offset {
			idx++
			return nil
		}
		if len(commits) >= limit {
			return io.EOF
		}
		commits = append(commits, commitToInfo(c))
		idx++
		return nil
	})
	if err != nil && err != io.EOF {
		return nil, fmt.Errorf("iterate log: %w", err)
	}
	return commits, nil
}

// GetCommit returns details about a single commit including changed files.
func (rm *RepoManager) GetCommit(repoID, sha string) (*CommitDetail, error) {
	repo, err := rm.openRepo(repoID)
	if err != nil {
		return nil, err
	}
	hash := plumbing.NewHash(sha)
	commit, err := repo.CommitObject(hash)
	if err != nil {
		return nil, fmt.Errorf("commit %q not found: %w", sha, err)
	}
	detail := &CommitDetail{CommitInfo: commitToInfo(commit)}
	diffs, err := rm.diffCommitParent(commit)
	if err == nil {
		detail.ChangedFiles = diffs
	}
	return detail, nil
}

// Diff computes the diff between two commits. If toSHA is empty, HEAD is used.
func (rm *RepoManager) Diff(repoID, fromSHA, toSHA string) ([]FileDiff, error) {
	repo, err := rm.openRepo(repoID)
	if err != nil {
		return nil, err
	}

	fromCommit, err := repo.CommitObject(plumbing.NewHash(fromSHA))
	if err != nil {
		return nil, fmt.Errorf("from commit %q not found: %w", fromSHA, err)
	}

	var toCommit *object.Commit
	if toSHA == "" {
		head, err := repo.Head()
		if err != nil {
			return nil, fmt.Errorf("resolve HEAD: %w", err)
		}
		toCommit, err = repo.CommitObject(head.Hash())
		if err != nil {
			return nil, fmt.Errorf("read HEAD commit: %w", err)
		}
	} else {
		toCommit, err = repo.CommitObject(plumbing.NewHash(toSHA))
		if err != nil {
			return nil, fmt.Errorf("to commit %q not found: %w", toSHA, err)
		}
	}

	fromTree, err := fromCommit.Tree()
	if err != nil {
		return nil, fmt.Errorf("from tree: %w", err)
	}
	toTree, err := toCommit.Tree()
	if err != nil {
		return nil, fmt.Errorf("to tree: %w", err)
	}

	changes, err := fromTree.Diff(toTree)
	if err != nil {
		return nil, fmt.Errorf("diff trees: %w", err)
	}

	return changesToDiffs(changes)
}

// Rollback creates a new commit whose tree matches the target commit.
func (rm *RepoManager) Rollback(repoID, targetSHA string) (*CommitInfo, error) {
	repo, err := rm.openRepo(repoID)
	if err != nil {
		return nil, err
	}
	targetCommit, err := repo.CommitObject(plumbing.NewHash(targetSHA))
	if err != nil {
		return nil, fmt.Errorf("target commit %q not found: %w", targetSHA, err)
	}
	head, err := repo.Head()
	if err != nil {
		return nil, fmt.Errorf("resolve HEAD: %w", err)
	}

	targetTree, err := targetCommit.Tree()
	if err != nil {
		return nil, fmt.Errorf("target tree: %w", err)
	}

	sig := &object.Signature{Name: "artifact-system", Email: "artifact@system", When: time.Now()}
	newCommit := &object.Commit{
		Author:    *sig,
		Committer: *sig,
		Message:   fmt.Sprintf("Rollback to %s", targetSHA[:12]),
		TreeHash:  targetTree.Hash,
	}
	newCommit.ParentHashes = append(newCommit.ParentHashes, head.Hash())

	obj := repo.Storer.NewEncodedObject()
	if err := newCommit.Encode(obj); err != nil {
		return nil, fmt.Errorf("encode commit: %w", err)
	}
	commitHash, err := repo.Storer.SetEncodedObject(obj)
	if err != nil {
		return nil, fmt.Errorf("store commit: %w", err)
	}

	ref := plumbing.NewHashReference(head.Name(), commitHash)
	if err := repo.Storer.SetReference(ref); err != nil {
		return nil, fmt.Errorf("update ref: %w", err)
	}

	stored, err := repo.CommitObject(commitHash)
	if err != nil {
		return nil, fmt.Errorf("re-read commit: %w", err)
	}
	info := commitToInfo(stored)
	return &info, nil
}

// ProgrammaticCommit creates a commit by applying file changes directly to the bare repo.
func (rm *RepoManager) ProgrammaticCommit(repoID string, changes []FileChange, message, author string) (*CommitInfo, error) {
	repo, err := rm.openRepo(repoID)
	if err != nil {
		return nil, err
	}
	head, err := repo.Head()
	if err != nil {
		return nil, fmt.Errorf("resolve HEAD: %w", err)
	}
	headCommit, err := repo.CommitObject(head.Hash())
	if err != nil {
		return nil, fmt.Errorf("read HEAD: %w", err)
	}
	currentTree, err := headCommit.Tree()
	if err != nil {
		return nil, fmt.Errorf("read tree: %w", err)
	}

	fileMap := make(map[string]*object.File)
	_ = currentTree.Files().ForEach(func(f *object.File) error {
		fileMap[f.Name] = f
		return nil
	})

	newBlobHashes := make(map[string]plumbing.Hash)
	deletePaths := make(map[string]bool)
	for _, ch := range changes {
		if ch.Delete {
			deletePaths[ch.Path] = true
			continue
		}
		obj := repo.Storer.NewEncodedObject()
		obj.SetType(plumbing.BlobObject)
		obj.SetSize(int64(len(ch.Content)))
		w, err := obj.Writer()
		if err != nil {
			return nil, fmt.Errorf("blob writer for %q: %w", ch.Path, err)
		}
		if _, err := w.Write(ch.Content); err != nil {
			_ = w.Close()
			return nil, fmt.Errorf("write blob %q: %w", ch.Path, err)
		}
		_ = w.Close()
		h, err := repo.Storer.SetEncodedObject(obj)
		if err != nil {
			return nil, fmt.Errorf("store blob %q: %w", ch.Path, err)
		}
		newBlobHashes[ch.Path] = h
	}

	var treeEntries []object.TreeEntry
	for name, f := range fileMap {
		if deletePaths[name] {
			continue
		}
		if h, ok := newBlobHashes[name]; ok {
			treeEntries = append(treeEntries, object.TreeEntry{Name: name, Mode: f.Mode, Hash: h})
			delete(newBlobHashes, name)
		} else {
			treeEntries = append(treeEntries, object.TreeEntry{Name: name, Mode: f.Mode, Hash: f.Hash})
		}
	}
	for name, h := range newBlobHashes {
		treeEntries = append(treeEntries, object.TreeEntry{Name: name, Mode: 0o100644, Hash: h})
	}
	sort.Slice(treeEntries, func(i, j int) bool { return treeEntries[i].Name < treeEntries[j].Name })

	treeHash, err := buildTree(repo, treeEntries)
	if err != nil {
		return nil, fmt.Errorf("build tree: %w", err)
	}

	sig := &object.Signature{Name: author, Email: author + "@agent", When: time.Now()}
	commit := &object.Commit{
		Author:    *sig,
		Committer: *sig,
		Message:   message,
		TreeHash:  treeHash,
	}
	commit.ParentHashes = append(commit.ParentHashes, head.Hash())

	obj := repo.Storer.NewEncodedObject()
	if err := commit.Encode(obj); err != nil {
		return nil, fmt.Errorf("encode commit: %w", err)
	}
	commitHash, err := repo.Storer.SetEncodedObject(obj)
	if err != nil {
		return nil, fmt.Errorf("store commit: %w", err)
	}

	ref := plumbing.NewHashReference(head.Name(), commitHash)
	if err := repo.Storer.SetReference(ref); err != nil {
		return nil, fmt.Errorf("update ref: %w", err)
	}

	stored, err := repo.CommitObject(commitHash)
	if err != nil {
		return nil, fmt.Errorf("re-read commit: %w", err)
	}
	info := commitToInfo(stored)
	return &info, nil
}

// Delete removes a repo from disk.
func (rm *RepoManager) Delete(repoID string) error {
	return rm.storage.RemoveRepo(repoID)
}

// Exists checks if a repo exists.
func (rm *RepoManager) Exists(repoID string) bool {
	return rm.storage.RepoExists(repoID)
}

// setSharedRepository sets core.sharedRepository=group in the repo config
// so git creates new objects with group-write permissions.
func setSharedRepository(repo *git.Repository) error {
	cfg, err := repo.Config()
	if err != nil {
		return err
	}
	cfg.Raw.SetOption("core", "", "sharedRepository", "group")
	return repo.SetConfig(cfg)
}

// --- internal helpers ---

func (rm *RepoManager) openRepo(repoID string) (*git.Repository, error) {
	repoPath := rm.storage.RepoPath(repoID)
	repo, err := git.PlainOpen(repoPath)
	if err != nil {
		return nil, fmt.Errorf("open repo %q: %w", repoID, err)
	}
	return repo, nil
}

func (rm *RepoManager) resolveTree(repoID, ref string) (*object.Tree, error) {
	repo, err := rm.openRepo(repoID)
	if err != nil {
		return nil, err
	}

	var commitHash plumbing.Hash
	if ref == "" || ref == "HEAD" {
		head, err := repo.Head()
		if err != nil {
			return nil, fmt.Errorf("resolve HEAD: %w", err)
		}
		commitHash = head.Hash()
	} else {
		commitHash = plumbing.NewHash(ref)
	}

	commit, err := repo.CommitObject(commitHash)
	if err != nil {
		return nil, fmt.Errorf("commit %s not found: %w", commitHash, err)
	}
	return commit.Tree()
}

func (rm *RepoManager) diffCommitParent(commit *object.Commit) ([]FileDiff, error) {
	commitTree, err := commit.Tree()
	if err != nil {
		return nil, err
	}
	if commit.NumParents() == 0 {
		var diffs []FileDiff
		_ = commitTree.Files().ForEach(func(f *object.File) error {
			diffs = append(diffs, FileDiff{Path: f.Name, Status: "added"})
			return nil
		})
		return diffs, nil
	}
	parent, err := commit.Parent(0)
	if err != nil {
		return nil, err
	}
	parentTree, err := parent.Tree()
	if err != nil {
		return nil, err
	}
	changes, err := parentTree.Diff(commitTree)
	if err != nil {
		return nil, err
	}
	return changesToDiffs(changes)
}

func changesToDiffs(changes object.Changes) ([]FileDiff, error) {
	var diffs []FileDiff
	for _, ch := range changes {
		action, err := ch.Action()
		if err != nil {
			continue
		}
		d := FileDiff{}
		switch action {
		case 0: // Insert
			d.Status = "added"
			d.Path = ch.To.Name
		case 1: // Delete
			d.Status = "deleted"
			d.Path = ch.From.Name
		case 2: // Modify
			d.Status = "modified"
			d.Path = ch.To.Name
		}

		patch, err := ch.Patch()
		if err == nil && patch != nil {
			d.Patch = patch.String()
		}
		diffs = append(diffs, d)
	}
	return diffs, nil
}

func commitToInfo(c *object.Commit) CommitInfo {
	return CommitInfo{
		SHA:       c.Hash.String(),
		Message:   strings.TrimSpace(c.Message),
		Author:    c.Author.Name,
		Timestamp: c.Author.When,
	}
}

func buildTree(repo *git.Repository, entries []object.TreeEntry) (plumbing.Hash, error) {
	files := make([]object.TreeEntry, 0)
	subtrees := make(map[string][]object.TreeEntry)
	var subtreeOrder []string

	for _, e := range entries {
		parts := strings.SplitN(e.Name, "/", 2)
		if len(parts) == 1 {
			files = append(files, e)
		} else {
			dir := parts[0]
			if _, exists := subtrees[dir]; !exists {
				subtreeOrder = append(subtreeOrder, dir)
			}
			subtrees[dir] = append(subtrees[dir], object.TreeEntry{
				Name: parts[1],
				Mode: e.Mode,
				Hash: e.Hash,
			})
		}
	}

	var allEntries []object.TreeEntry
	allEntries = append(allEntries, files...)
	for _, dir := range subtreeOrder {
		subHash, err := buildTree(repo, subtrees[dir])
		if err != nil {
			return plumbing.ZeroHash, err
		}
		allEntries = append(allEntries, object.TreeEntry{
			Name: dir,
			Mode: 0o040000,
			Hash: subHash,
		})
	}

	sort.Slice(allEntries, func(i, j int) bool { return allEntries[i].Name < allEntries[j].Name })

	tree := &object.Tree{Entries: allEntries}
	obj := repo.Storer.NewEncodedObject()
	if err := tree.Encode(obj); err != nil {
		return plumbing.ZeroHash, err
	}
	return repo.Storer.SetEncodedObject(obj)
}

func mimeFromPath(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".md":
		return "text/markdown"
	case ".json":
		return "application/json"
	case ".yaml", ".yml":
		return "application/yaml"
	case ".html", ".htm":
		return "text/html"
	case ".css":
		return "text/css"
	case ".js":
		return "application/javascript"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".svg":
		return "image/svg+xml"
	case ".pdf":
		return "application/pdf"
	case ".txt":
		return "text/plain"
	default:
		return ""
	}
}

func isTextContent(data []byte) bool {
	for _, b := range data {
		if b == 0 {
			return false
		}
	}
	return true
}
