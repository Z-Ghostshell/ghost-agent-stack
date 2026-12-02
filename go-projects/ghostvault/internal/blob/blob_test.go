package blob

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
)

func TestBlobWriteRead(t *testing.T) {
	root := t.TempDir()
	bs, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	tid := uuid.New()
	data := []byte("hello world")

	rel, sha, size, err := bs.Write(tid, data)
	if err != nil {
		t.Fatal(err)
	}
	if size != int64(len(data)) {
		t.Errorf("size %d != %d", size, len(data))
	}
	got, err := bs.Read(rel)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatalf("read mismatch: %q", got)
	}

	rel2, sha2, _, err := bs.Write(tid, data)
	if err != nil {
		t.Fatal(err)
	}
	if rel != rel2 || sha != sha2 {
		t.Fatalf("hash should be deterministic")
	}

	if !bytes.Contains([]byte(rel), []byte(sha[:2])) {
		t.Errorf("expected sharded path, got %s", rel)
	}

	if err := bs.Remove(rel); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, rel)); !os.IsNotExist(err) {
		t.Fatalf("expected gone, got %v", err)
	}
}

func TestCopyToShareUsesImmutableGenerations(t *testing.T) {
	root := t.TempDir()
	bs, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	tid := uuid.New()
	shareID := uuid.New()
	oldGeneration := uuid.New()
	newGeneration := uuid.New()

	oldSrc, _, _, err := bs.Write(tid, []byte("old content"))
	if err != nil {
		t.Fatal(err)
	}
	oldRel, _, err := bs.CopyToShare(oldSrc, shareID, oldGeneration, "index.html")
	if err != nil {
		t.Fatal(err)
	}

	newData := []byte("brand new content, longer")
	newSrc, _, _, err := bs.Write(tid, newData)
	if err != nil {
		t.Fatal(err)
	}
	newRel, size, err := bs.CopyToShare(newSrc, shareID, newGeneration, "index.html")
	if err != nil {
		t.Fatal(err)
	}
	if oldRel == newRel {
		t.Fatal("snapshot generations must use different paths")
	}
	if size != int64(len(newData)) {
		t.Fatalf("snapshot size %d != %d", size, len(newData))
	}
	oldData, err := bs.Read(oldRel)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(oldData, []byte("old content")) {
		t.Fatalf("old snapshot changed: got %q", oldData)
	}
	if err := bs.RemoveShareGeneration(shareID, newGeneration); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(bs.AbsPath(newRel)); !os.IsNotExist(err) {
		t.Fatalf("expected generation removed, got %v", err)
	}
	if err := bs.RemoveShareBlobPaths([]string{oldRel}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(bs.AbsPath(oldRel)); !os.IsNotExist(err) {
		t.Fatalf("expected old snapshot removed, got %v", err)
	}
}
