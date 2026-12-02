package api

import (
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func TestSanitizeImageNoteImages(t *testing.T) {
	t.Run("rejects empty", func(t *testing.T) {
		if _, ok := sanitizeImageNoteImages(nil); ok {
			t.Fatal("expected empty list to fail")
		}
	})

	t.Run("keeps valid images and drops bad ones", func(t *testing.T) {
		got, ok := sanitizeImageNoteImages([]types.ImagePart{
			{Data: "iVBOR", MimeType: "image/png"},
			{Data: "", MimeType: "image/png"},
			{Data: "xyz", MimeType: "image/svg+xml"},
			{Data: "abc", MimeType: "image/jpeg"},
		})
		if !ok {
			t.Fatal("expected success")
		}
		if len(got) != 2 {
			t.Fatalf("got %d images, want 2", len(got))
		}
		if got[0].MimeType != "image/png" || got[1].MimeType != "image/jpeg" {
			t.Fatalf("unexpected mimes: %+v", got)
		}
	})

	t.Run("caps at maxImageNoteImages", func(t *testing.T) {
		in := make([]types.ImagePart, maxImageNoteImages+3)
		for i := range in {
			in[i] = types.ImagePart{Data: "x", MimeType: "image/png"}
		}
		got, ok := sanitizeImageNoteImages(in)
		if !ok {
			t.Fatal("expected success")
		}
		if len(got) != maxImageNoteImages {
			t.Fatalf("got %d, want %d", len(got), maxImageNoteImages)
		}
	})

	t.Run("rejects oversized base64", func(t *testing.T) {
		big := strings.Repeat("a", sketchMaxB64Bytes+1)
		if _, ok := sanitizeImageNoteImages([]types.ImagePart{
			{Data: big, MimeType: "image/png"},
		}); ok {
			t.Fatal("expected oversized image to fail")
		}
	})
}
