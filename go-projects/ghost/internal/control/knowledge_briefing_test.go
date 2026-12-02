package control

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
)

// briefingKnowledgeStub implements store.KnowledgeStore enough for buildKnowledgeBriefingBody tests.
type briefingKnowledgeStub struct {
	entries       []*store.Knowledge
	nonOwnerWrite map[string]bool
}

func (b *briefingKnowledgeStub) ForAgent(_ context.Context, _ string) ([]*store.Knowledge, error) {
	return b.entries, nil
}

func (b *briefingKnowledgeStub) HasPermission(_ context.Context, knowledgeID, agentID, permission string) (bool, error) {
	var k *store.Knowledge
	for _, e := range b.entries {
		if e.ID == knowledgeID {
			k = e
			break
		}
	}
	if k == nil {
		return false, errors.New("unknown knowledge id")
	}
	if k.OwnerID != "" && k.OwnerID == agentID {
		return true, nil
	}
	if permission == "read" {
		return true, nil
	}
	return b.nonOwnerWrite[knowledgeID], nil
}

func (b *briefingKnowledgeStub) Create(context.Context, *store.Knowledge) error {
	return errors.New("not implemented")
}
func (b *briefingKnowledgeStub) Get(context.Context, string) (*store.Knowledge, error) {
	return nil, errors.New("not implemented")
}
func (b *briefingKnowledgeStub) Update(context.Context, *store.Knowledge) error {
	return errors.New("not implemented")
}
func (b *briefingKnowledgeStub) Delete(context.Context, string) error {
	return errors.New("not implemented")
}
func (b *briefingKnowledgeStub) List(context.Context, string) ([]*store.Knowledge, error) {
	return nil, errors.New("not implemented")
}
func (b *briefingKnowledgeStub) ListByTeam(context.Context, string) ([]*store.Knowledge, error) {
	return nil, errors.New("not implemented")
}
func (b *briefingKnowledgeStub) DeleteByTeam(context.Context, string) (int, error) {
	return 0, errors.New("not implemented")
}
func (b *briefingKnowledgeStub) DeleteAll(context.Context) (int, error) {
	return 0, errors.New("not implemented")
}
func (b *briefingKnowledgeStub) GrantAccess(context.Context, string, string, string, string) error {
	return errors.New("not implemented")
}
func (b *briefingKnowledgeStub) RevokeAccess(context.Context, string, string, string, string) error {
	return errors.New("not implemented")
}
func (b *briefingKnowledgeStub) SetAccessList(context.Context, string, []store.KnowledgeAccess) error {
	return errors.New("not implemented")
}
func (b *briefingKnowledgeStub) ListAccess(context.Context, string) ([]store.KnowledgeAccess, error) {
	return nil, errors.New("not implemented")
}
func (b *briefingKnowledgeStub) TransferOwner(context.Context, string, string) error {
	return errors.New("not implemented")
}
func (b *briefingKnowledgeStub) OrphanByOwner(context.Context, string) error {
	return errors.New("not implemented")
}
func (b *briefingKnowledgeStub) RevokeAllAgentAccess(context.Context, string) error {
	return errors.New("not implemented")
}
func (b *briefingKnowledgeStub) GarbageCollect(context.Context) (int, error) {
	return 0, errors.New("not implemented")
}

func TestBuildKnowledgeBriefingBody_accessTags(t *testing.T) {
	t.Parallel()
	agentID := "agent-1"
	now := time.Now()
	stub := &briefingKnowledgeStub{
		entries: []*store.Knowledge{
			{ID: "owned-1", OwnerID: agentID, Title: "My notes", Content: "x", CreatedAt: now, UpdatedAt: now},
			{ID: "shared-ro", OwnerID: "other", Title: "Handbook", Content: "y", CreatedAt: now, UpdatedAt: now},
			{ID: "shared-rw", OwnerID: "other", Title: "Collab", Content: "z", CreatedAt: now, UpdatedAt: now},
		},
		nonOwnerWrite: map[string]bool{"shared-rw": true},
	}
	body, err := buildKnowledgeBriefingBody(context.Background(), stub, agentID)
	if err != nil {
		t.Fatal(err)
	}
	if body == "" {
		t.Fatal("expected non-empty body")
	}
	wantSub := []string{
		"My notes (id: owned-1) [own]",
		"Handbook (id: shared-ro) [read]",
		"Collab (id: shared-rw) [read/write]",
	}
	for _, w := range wantSub {
		if !strings.Contains(body, w) {
			t.Errorf("body should contain %q\nfull:\n%s", w, body)
		}
	}
}
