package blob

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/google/uuid"
)

type Store struct {
	Root string
}

func New(root string) (*Store, error) {
	if root == "" {
		return nil, errors.New("blob root is empty")
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, fmt.Errorf("mkdir blob root: %w", err)
	}
	return &Store{Root: root}, nil
}

func (s *Store) RelPath(tenantID uuid.UUID, sha256hex string) string {
	if len(sha256hex) < 4 {
		return filepath.Join(tenantID.String(), sha256hex)
	}
	return filepath.Join(tenantID.String(), sha256hex[:2], sha256hex[2:4], sha256hex)
}

func (s *Store) AbsPath(rel string) string {
	return filepath.Join(s.Root, rel)
}

// Write hashes the bytes, writes them under tenant/sha[:2]/sha[2:4]/sha,
// and returns the (relative blob path, sha256 hex, size). Idempotent.
func (s *Store) Write(tenantID uuid.UUID, data []byte) (rel string, sha string, size int64, err error) {
	h := sha256.Sum256(data)
	sha = hex.EncodeToString(h[:])
	rel = s.RelPath(tenantID, sha)
	abs := s.AbsPath(rel)

	if fi, err := os.Stat(abs); err == nil && !fi.IsDir() {
		return rel, sha, fi.Size(), nil
	}

	dir := filepath.Dir(abs)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", 0, fmt.Errorf("mkdir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".tmp-blob-*")
	if err != nil {
		return "", "", 0, fmt.Errorf("tmp: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	n, err := tmp.Write(data)
	if err != nil {
		_ = tmp.Close()
		return "", "", 0, fmt.Errorf("write: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", "", 0, err
	}
	if err := os.Rename(tmpName, abs); err != nil {
		return "", "", 0, fmt.Errorf("rename: %w", err)
	}
	return rel, sha, int64(n), nil
}

func (s *Store) Read(rel string) ([]byte, error) {
	abs := s.AbsPath(rel)
	f, err := os.Open(abs)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(f)
}

func (s *Store) Remove(rel string) error {
	if rel == "" {
		return nil
	}
	abs := s.AbsPath(rel)
	if err := os.Remove(abs); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// ShareRelPath returns a blob path scoped to a share snapshot generation.
func (s *Store) ShareRelPath(shareID, generationID uuid.UUID, filePath string) string {
	return filepath.Join("shares", shareID.String(), generationID.String(), filepath.FromSlash(filePath))
}

// CopyToShare copies an existing blob into an unpublished snapshot generation.
func (s *Store) CopyToShare(srcRel string, shareID, generationID uuid.UUID, filePath string) (rel string, size int64, err error) {
	src, err := os.Open(s.AbsPath(srcRel))
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = src.Close() }()

	rel = s.ShareRelPath(shareID, generationID, filePath)
	abs := s.AbsPath(rel)
	dir := filepath.Dir(abs)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", 0, fmt.Errorf("mkdir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".tmp-share-*")
	if err != nil {
		return "", 0, fmt.Errorf("tmp: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	n, err := io.Copy(tmp, src)
	if err != nil {
		_ = tmp.Close()
		return "", 0, fmt.Errorf("copy: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", 0, err
	}
	if err := os.Rename(tmpName, abs); err != nil {
		return "", 0, fmt.Errorf("rename: %w", err)
	}
	return rel, n, nil
}

func (s *Store) RemoveShareGeneration(shareID, generationID uuid.UUID) error {
	return os.RemoveAll(s.AbsPath(filepath.Join("shares", shareID.String(), generationID.String())))
}

func (s *Store) RemoveShareBlobPaths(paths []string) error {
	for _, rel := range paths {
		if err := s.Remove(rel); err != nil {
			return err
		}
	}
	return nil
}
