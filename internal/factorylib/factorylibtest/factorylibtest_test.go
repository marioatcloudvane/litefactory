package factorylibtest

import (
	"path/filepath"
	"testing"

	"github.com/cloudvane/litefactory/internal/factorylib"
)

// Run with -trimpath, as exported by the Makefile: runtime source filenames
// then contain module import paths rather than checkout paths.
func TestSourceDirLoadsCheckoutLibrary(t *testing.T) {
	source := SourceDir()
	if !filepath.IsAbs(source) {
		t.Errorf("SourceDir() = %q, want an absolute checkout path", source)
	}
	if _, err := factorylib.ReadSource(t.Context(), source); err != nil {
		t.Fatalf("read checkout library: %v", err)
	}
	t.Run("repository root", func(t *testing.T) {
		t.Chdir(filepath.Join(source, "..", "..", ".."))
		if got := SourceDir(); got != source {
			t.Fatalf("SourceDir() = %q, want %q", got, source)
		}
	})
}
