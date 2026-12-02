package artifact

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCreateTemplateRepoDefaultBusiness(t *testing.T) {
	src := os.Getenv("TEMPLATE_SRC")
	if src == "" && os.Getenv("GHOST_CONFIG_ASSETS") != "" {
		src = filepath.Join(os.Getenv("GHOST_CONFIG_ASSETS"), "architect/templates")
	}
	if _, err := os.Stat(filepath.Join(src, "default-business")); err != nil {
		t.Skip("default-business template not found under", src)
	}
	tmp := t.TempDir()
	rm := &RepoManager{storage: NewStorage(tmp, src)}
	if err := rm.createTemplateRepo("default-business"); err != nil {
		t.Fatal(err)
	}
}
