package api

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
)

func TestSearchHitOutJSONIncludesCollection(t *testing.T) {
	t.Parallel()
	colID := uuid.MustParse("aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee")
	hit := searchHitOut{
		ChunkID:      uuid.MustParse("11111111-1111-1111-1111-111111111111"),
		VersionID:    uuid.MustParse("22222222-2222-2222-2222-222222222222"),
		DocumentID:   uuid.MustParse("33333333-3333-3333-3333-333333333333"),
		CollectionID: colID,
		Collection:   "research",
		Path:         "ai-infra/ddp.md",
		Ord:          0,
		Score:        0.5,
		Snippet:      "DDP vs FSDP",
		MimeType:     "text/markdown",
	}
	b, err := json.Marshal(hit)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	if raw["collection"] != "research" {
		t.Fatalf("collection = %v, want research", raw["collection"])
	}
	if raw["collection_id"] != colID.String() {
		t.Fatalf("collection_id = %v, want %s", raw["collection_id"], colID)
	}
	if raw["path"] != "ai-infra/ddp.md" {
		t.Fatalf("path = %v", raw["path"])
	}
}
