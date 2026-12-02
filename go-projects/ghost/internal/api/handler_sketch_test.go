package api

import (
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func TestSanitizeSketchImage(t *testing.T) {
	t.Run("accepts png and trims data", func(t *testing.T) {
		got, ok := sanitizeSketchImage(types.ImagePart{Data: "  iVBOR  ", MimeType: "image/png"})
		if !ok {
			t.Fatal("expected valid png to be accepted")
		}
		if got.Data != "iVBOR" {
			t.Errorf("data not trimmed: %q", got.Data)
		}
	})

	t.Run("defaults empty mime to png", func(t *testing.T) {
		got, ok := sanitizeSketchImage(types.ImagePart{Data: "iVBOR", MimeType: ""})
		if !ok || got.MimeType != "image/png" {
			t.Errorf("expected default image/png, got ok=%v mime=%q", ok, got.MimeType)
		}
	})

	t.Run("lowercases mime", func(t *testing.T) {
		got, ok := sanitizeSketchImage(types.ImagePart{Data: "iVBOR", MimeType: "IMAGE/JPEG"})
		if !ok || got.MimeType != "image/jpeg" {
			t.Errorf("expected image/jpeg, got ok=%v mime=%q", ok, got.MimeType)
		}
	})

	t.Run("rejects disallowed mime", func(t *testing.T) {
		if _, ok := sanitizeSketchImage(types.ImagePart{Data: "iVBOR", MimeType: "image/svg+xml"}); ok {
			t.Error("expected svg to be rejected")
		}
	})

	t.Run("rejects empty and oversized", func(t *testing.T) {
		if _, ok := sanitizeSketchImage(types.ImagePart{Data: "", MimeType: "image/png"}); ok {
			t.Error("expected empty data to be rejected")
		}
		big := strings.Repeat("A", sketchMaxB64Bytes+1)
		if _, ok := sanitizeSketchImage(types.ImagePart{Data: big, MimeType: "image/png"}); ok {
			t.Error("expected oversized image to be rejected")
		}
	})
}
