package api

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/store"
)

func TestBuildHTMLPackageIncludeSet_EmptyIncludesAll(t *testing.T) {
	set, err := buildHTMLPackageIncludeSet(nil)
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if set != nil {
		t.Fatalf("expected nil set for empty paths, got %v", set)
	}

	set, err = buildHTMLPackageIncludeSet([]string{})
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if set != nil {
		t.Fatalf("expected nil set for empty slice, got %v", set)
	}
}

func TestBuildHTMLPackageIncludeSet_Subset(t *testing.T) {
	set, err := buildHTMLPackageIncludeSet([]string{"index.html", "assets/app.css"})
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if len(set) != 2 || !set["index.html"] || !set["assets/app.css"] {
		t.Fatalf("unexpected set: %v", set)
	}
}

func TestBuildHTMLPackageIncludeSet_TrimsWhitespace(t *testing.T) {
	set, err := buildHTMLPackageIncludeSet([]string{" index.html ", "assets/app.js"})
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if !set["index.html"] || !set["assets/app.js"] {
		t.Fatalf("unexpected set: %v", set)
	}
}

func TestBuildHTMLPackageIncludeSet_RejectsEmptyEntry(t *testing.T) {
	_, err := buildHTMLPackageIncludeSet([]string{"index.html", "  "})
	if err == nil || !errors.Is(err, errShareValidation) {
		t.Fatalf("expected validation error, got %v", err)
	}
}

func TestBuildHTMLPackageIncludeSet_RejectsInvalidPath(t *testing.T) {
	_, err := buildHTMLPackageIncludeSet([]string{"../escape.html"})
	if err == nil || !errors.Is(err, errShareValidation) {
		t.Fatalf("expected validation error, got %v", err)
	}
}

func TestVersionShareableForSnapshot(t *testing.T) {
	if !versionShareableForSnapshot(&store.DocumentVersion{Status: store.VersionPending, BlobPath: "b/x"}) {
		t.Fatal("pending version with blob should be shareable")
	}
	if !versionShareableForSnapshot(&store.DocumentVersion{Status: store.VersionReady, BlobPath: "b/x"}) {
		t.Fatal("ready version should be shareable")
	}
	if !versionShareableForSnapshot(&store.DocumentVersion{Status: store.VersionFailed, BlobPath: "b/x"}) {
		t.Fatal("failed version with blob should be shareable")
	}
	if versionShareableForSnapshot(&store.DocumentVersion{Status: store.VersionFailed, BlobPath: ""}) {
		t.Fatal("failed version without blob should not be shareable")
	}
}

func TestExpectedGalleryMIME(t *testing.T) {
	tests := []struct {
		path string
		mime string
		ok   bool
	}{
		{path: "photo.png", mime: "image/png", ok: true},
		{path: "photo.jpg", mime: "image/jpeg", ok: true},
		{path: "photo.jpeg", mime: "image/jpeg", ok: true},
		{path: "photo.webp", mime: "image/webp", ok: true},
		{path: "photo.gif"},
	}
	for _, tt := range tests {
		mime, ok := expectedGalleryMIME(tt.path)
		if mime != tt.mime || ok != tt.ok {
			t.Fatalf("expectedGalleryMIME(%q)=(%q, %v), want (%q, %v)", tt.path, mime, ok, tt.mime, tt.ok)
		}
	}
}

func TestCanonicalGalleryImage(t *testing.T) {
	tests := []struct {
		name string
		path string
		mime string
		want bool
	}{
		{name: "png", path: "cover.PNG", mime: "image/png", want: true},
		{name: "jpeg", path: "nested/photo.jpeg", mime: "image/jpeg", want: true},
		{name: "jpg", path: "photo.jpg", mime: "image/jpeg; charset=binary", want: true},
		{name: "webp", path: "photo.webp", mime: "IMAGE/WEBP", want: true},
		{name: "unlabeled webp", path: "photo.webp", mime: "", want: true},
		{name: "octet-stream png", path: "cover.png", mime: "application/octet-stream", want: true},
		{name: "text/plain jpeg", path: "photo.jpg", mime: "text/plain", want: true},
		{name: "extension mismatch", path: "photo.png", mime: "image/jpeg"},
		{name: "noncanonical jpeg mime", path: "photo.jpg", mime: "image/jpg"},
		{name: "gif", path: "photo.gif", mime: "image/gif"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isCanonicalGalleryImage(tt.path, tt.mime); got != tt.want {
				t.Fatalf("isCanonicalGalleryImage(%q, %q)=%v, want %v", tt.path, tt.mime, got, tt.want)
			}
		})
	}
}

func TestResolvePhotoGalleryShareRejectsInvalidRequestBeforeLookup(t *testing.T) {
	tests := []struct {
		name         string
		folderPrefix string
		entryPath    string
		paths        []string
		message      string
	}{
		{name: "missing folder", paths: []string{"a.png", "b.jpg"}, message: "folder_prefix is required"},
		{name: "unsafe folder", folderPrefix: "photos//trip", paths: []string{"a.png", "b.jpg"}, message: "invalid folder_prefix"},
		{name: "entry path", folderPrefix: "photos", entryPath: "index.html", paths: []string{"a.png", "b.jpg"}, message: "does not accept entry_path"},
		{name: "too few", folderPrefix: "photos", paths: []string{"a.png"}, message: "between 2 and 1000"},
		{name: "too many", folderPrefix: "photos", paths: make([]string, 1001), message: "between 2 and 1000"},
		{name: "unsafe path", folderPrefix: "photos", paths: []string{"../a.png", "b.jpg"}, message: "invalid path"},
		{name: "empty segment", folderPrefix: "photos", paths: []string{"nested//a.png", "b.jpg"}, message: "invalid path"},
		{name: "backslash", folderPrefix: "photos", paths: []string{"nested\\a.png", "b.jpg"}, message: "invalid path"},
		{name: "duplicate", folderPrefix: "photos", paths: []string{"a.png", "a.png"}, message: "duplicate path"},
		{name: "unsupported extension", folderPrefix: "photos", paths: []string{"a.gif", "b.jpg"}, message: "matching .png"},
	}
	server := &Server{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := server.resolvePhotoGalleryShare(nil, uuid.Nil, uuid.Nil, tt.folderPrefix, tt.entryPath, tt.paths)
			if err == nil || !errors.Is(err, errShareValidation) || !strings.Contains(err.Error(), tt.message) {
				t.Fatalf("expected validation error containing %q, got %v", tt.message, err)
			}
		})
	}
}

func TestAddGallerySnapshotSize(t *testing.T) {
	total, err := addGallerySnapshotSize(maxPhotoGallerySnapshotBytes-10, 10)
	if err != nil || total != maxPhotoGallerySnapshotBytes {
		t.Fatalf("expected exact limit, total=%d err=%v", total, err)
	}
	if _, err := addGallerySnapshotSize(maxPhotoGallerySnapshotBytes, 1); err == nil || !errors.Is(err, errShareValidation) {
		t.Fatalf("expected aggregate size validation error, got %v", err)
	}
}

func TestGalleryUnlockPayloadUsesGalleryItemsContract(t *testing.T) {
	files := []*store.ShareFile{
		{Path: "trip/second.webp", MimeType: "image/webp", SizeBytes: 22},
		{Path: "first.jpg", MimeType: "image/jpeg", SizeBytes: 11},
	}
	gallery := galleryPayload(files)
	if gallery["version"] != 1 {
		t.Fatalf("version=%v", gallery["version"])
	}
	items, ok := gallery["items"].([]map[string]any)
	if !ok || len(items) != 2 {
		t.Fatalf("items=%#v", gallery["items"])
	}
	if items[0]["path"] != "trip/second.webp" || items[0]["name"] != "second.webp" {
		t.Fatalf("first item=%v", items[0])
	}
	if _, exists := gallery["files"]; exists {
		t.Fatal("gallery must use items, not files")
	}
}

func TestResolveShareSourcePath(t *testing.T) {
	got := resolveShareSourcePath(store.ShareTypeSingleFile, []string{"notes/readme.md"}, "")
	if got != "notes/readme.md" {
		t.Fatalf("single_file source_path=%q", got)
	}
	got = resolveShareSourcePath(store.ShareTypeHTMLPackage, nil, "pitch-deck/forecasting")
	if got != "pitch-deck/forecasting/" {
		t.Fatalf("html_package source_path=%q", got)
	}
	got = resolveShareSourcePath(store.ShareTypePhotoGallery, []string{"ignored.png"}, "photos/trip")
	if got != "photos/trip/" {
		t.Fatalf("photo_gallery source_path=%q", got)
	}
}

func TestGalleryShareMIMECanonicalizesGenericTypes(t *testing.T) {
	if got := galleryShareMIME("album/22168.webp", "text/plain"); got != "image/webp" {
		t.Fatalf("webp=%q", got)
	}
	if got := shareFileMIME(store.ShareTypePhotoGallery, "cover.png", "application/octet-stream"); got != "image/png" {
		t.Fatalf("png=%q", got)
	}
	if got := shareFileMIME(store.ShareTypeHTMLPackage, "index.html", "text/html"); got != "text/html" {
		t.Fatalf("html package should keep stored mime, got %q", got)
	}
}

func TestShareToJSONIncludesSourceMetadata(t *testing.T) {
	source := "pitch-deck/forecasting/"
	out := shareToJSON(&store.Share{
		ShareType:   store.ShareTypeHTMLPackage,
		DisplayName: "Forecasting",
		EntryPath:   "index.html",
		SourcePath:  &source,
	}, []string{"index.html", "style.css"})
	if out["collection_id"] == nil {
		t.Fatal("expected collection_id key")
	}
	if out["source_path"] != source {
		t.Fatalf("source_path=%v", out["source_path"])
	}
	paths, ok := out["snapshot_paths"].([]string)
	if !ok || len(paths) != 2 {
		t.Fatalf("snapshot_paths=%v", out["snapshot_paths"])
	}
}
