package artifact

import (
	"fmt"
	"os"
	"path/filepath"
)

// Storage manages the directory layout for bare Git repos.
//
// Layout:
//
//	{baseDir}/              (e.g. /mnt/repos)
//	├── templates/
//	│   └── {name}.git/
//	├── {repoID}/           (bare repo per business, repoID = business_slug)
//	└── ...
type Storage struct {
	BaseDir      string
	TemplatesDir string // source template files (read-only, mounted from architect/templates/)
}

func NewStorage(baseDir, templatesDir string) *Storage {
	return &Storage{BaseDir: baseDir, TemplatesDir: templatesDir}
}

// RepoPath returns the filesystem path for a business's bare repo.
func (s *Storage) RepoPath(repoID string) string {
	return filepath.Join(s.BaseDir, repoID)
}

// TemplateRepoPath returns the path for a bare template repo.
func (s *Storage) TemplateRepoPath(name string) string {
	return filepath.Join(s.BaseDir, "templates", name+".git")
}

// TemplateSourcePath returns the path for template source files (read-only mount).
func (s *Storage) TemplateSourcePath(name string) string {
	return filepath.Join(s.TemplatesDir, name)
}

// RepoExists checks if a bare repo exists on disk.
func (s *Storage) RepoExists(repoID string) bool {
	_, err := os.Stat(s.RepoPath(repoID))
	return err == nil
}

// ListRepos returns all repo IDs that have repos on disk.
func (s *Storage) ListRepos() ([]string, error) {
	var ids []string
	entries, err := os.ReadDir(s.BaseDir)
	if err != nil {
		return nil, fmt.Errorf("read base dir: %w", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == "templates" {
			continue
		}
		ids = append(ids, entry.Name())
	}
	return ids, nil
}

// RemoveRepo deletes a bare repo from disk.
func (s *Storage) RemoveRepo(repoID string) error {
	return os.RemoveAll(s.RepoPath(repoID))
}

// EnsureBaseDir creates the base directory if it doesn't exist.
func (s *Storage) EnsureBaseDir() error {
	return os.MkdirAll(s.BaseDir, 0o755)
}

const agentsGID = 1500

// MakeGroupWritable sets a repo directory to be group-writable by the 'agents'
// group (GID 1500). This allows per-agent sandbox users in the devtools
// container to push objects into bare repos created by the artifact-system.
//
// It sets the setgid bit on directories so new files inherit the group, and
// configures git's core.sharedRepository=group so git itself creates new
// objects with group-write permissions.
func (s *Storage) MakeGroupWritable(repoPath string) error {
	return filepath.WalkDir(repoPath, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := os.Chown(path, -1, agentsGID); err != nil {
			return fmt.Errorf("chgrp %s: %w", path, err)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		mode := info.Mode()
		if d.IsDir() {
			// 02775: setgid + rwxrwxr-x
			if err := os.Chmod(path, mode|0o2775); err != nil {
				return fmt.Errorf("chmod dir %s: %w", path, err)
			}
		} else {
			// 0664: rw-rw-r--
			if err := os.Chmod(path, mode|0o0664); err != nil {
				return fmt.Errorf("chmod file %s: %w", path, err)
			}
		}
		return nil
	})
}

// FixAllRepoPermissions walks all repos under BaseDir and makes each
// group-writable. Called on startup to fix repos created before the
// permission model was introduced.
func (s *Storage) FixAllRepoPermissions() error {
	entries, err := os.ReadDir(s.BaseDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		repoPath := filepath.Join(s.BaseDir, entry.Name())
		if err := s.MakeGroupWritable(repoPath); err != nil {
			return fmt.Errorf("fix perms for %s: %w", entry.Name(), err)
		}
	}
	return nil
}
