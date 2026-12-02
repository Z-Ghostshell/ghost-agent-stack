package artifact

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// SeedTemplates scans the templates source directory and creates bare template
// repos for any templates that don't already exist. Called on startup.
func (rm *RepoManager) SeedTemplates() error {
	srcDir := rm.storage.TemplatesDir
	if srcDir == "" {
		slog.Info("no templates directory configured, skipping seed")
		return nil
	}
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		if os.IsNotExist(err) {
			slog.Info("templates directory does not exist", "path", srcDir)
			return nil
		}
		return fmt.Errorf("read templates dir: %w", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		repoPath := rm.storage.TemplateRepoPath(name)
		if rm.reseedTemplates {
			if err := os.RemoveAll(repoPath); err != nil {
				return fmt.Errorf("remove template repo %q for reseed: %w", name, err)
			}
			slog.Info("reseed template repo from source", "name", name)
		} else if _, err := os.Stat(repoPath); err == nil {
			slog.Debug("template repo already exists", "name", name)
			continue
		}
		slog.Info("creating template repo", "name", name)
		if err := rm.createTemplateRepo(name); err != nil {
			return fmt.Errorf("create template %q: %w", name, err)
		}
	}
	return nil
}

// createTemplateRepo initializes a bare repo and commits all files from the
// template source directory as the initial commit.
func (rm *RepoManager) createTemplateRepo(name string) error {
	srcPath := rm.storage.TemplateSourcePath(name)
	repoPath := rm.storage.TemplateRepoPath(name)

	if err := os.MkdirAll(filepath.Dir(repoPath), 0o755); err != nil {
		return fmt.Errorf("create templates dir: %w", err)
	}

	repo, err := git.PlainInit(repoPath, true)
	if err != nil {
		return fmt.Errorf("init bare repo: %w", err)
	}

	// Walk the source directory and create blob objects for each file
	var treeEntries []object.TreeEntry
	err = filepath.WalkDir(srcPath, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		relPath, err := filepath.Rel(srcPath, path)
		if err != nil {
			return err
		}
		relPath = filepath.ToSlash(relPath)

		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read %s: %w", relPath, err)
		}

		obj := repo.Storer.NewEncodedObject()
		obj.SetType(plumbing.BlobObject)
		obj.SetSize(int64(len(data)))
		w, err := obj.Writer()
		if err != nil {
			return fmt.Errorf("blob writer: %w", err)
		}
		if _, err := w.Write(data); err != nil {
			_ = w.Close()
			return fmt.Errorf("write blob: %w", err)
		}
		_ = w.Close()

		hash, err := repo.Storer.SetEncodedObject(obj)
		if err != nil {
			return fmt.Errorf("store blob: %w", err)
		}
		treeEntries = append(treeEntries, object.TreeEntry{
			Name: relPath,
			Mode: 0o100644,
			Hash: hash,
		})
		return nil
	})
	if err != nil {
		_ = os.RemoveAll(repoPath)
		return fmt.Errorf("walk template files: %w", err)
	}

	if len(treeEntries) == 0 {
		_ = os.RemoveAll(repoPath)
		return fmt.Errorf("template %q has no files", name)
	}

	treeHash, err := buildTree(repo, treeEntries)
	if err != nil {
		_ = os.RemoveAll(repoPath)
		return fmt.Errorf("build tree: %w", err)
	}

	sig := &object.Signature{
		Name:  "artifact-system",
		Email: "artifact@system",
		When:  time.Now(),
	}
	commit := &object.Commit{
		Author:    *sig,
		Committer: *sig,
		Message:   fmt.Sprintf("Initialize template: %s", name),
		TreeHash:  treeHash,
	}

	obj := repo.Storer.NewEncodedObject()
	if err := commit.Encode(obj); err != nil {
		_ = os.RemoveAll(repoPath)
		return fmt.Errorf("encode commit: %w", err)
	}
	commitHash, err := repo.Storer.SetEncodedObject(obj)
	if err != nil {
		_ = os.RemoveAll(repoPath)
		return fmt.Errorf("store commit: %w", err)
	}

	ref := plumbing.NewHashReference(plumbing.ReferenceName("refs/heads/main"), commitHash)
	if err := repo.Storer.SetReference(ref); err != nil {
		_ = os.RemoveAll(repoPath)
		return fmt.Errorf("set HEAD: %w", err)
	}
	headRef := plumbing.NewSymbolicReference(plumbing.HEAD, "refs/heads/main")
	if err := repo.Storer.SetReference(headRef); err != nil {
		_ = os.RemoveAll(repoPath)
		return fmt.Errorf("set symbolic HEAD: %w", err)
	}

	if err := setSharedRepository(repo); err != nil {
		slog.Warn("failed to set shared config for template", "name", name, "error", err)
	}
	if err := rm.storage.MakeGroupWritable(repoPath); err != nil {
		slog.Warn("failed to fix template repo perms", "name", name, "error", err)
	}

	slog.Info("template repo created", "name", name, "files", len(treeEntries), "commit", commitHash.String()[:12])
	return nil
}
