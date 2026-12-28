package scantrigger

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscImageScope(t *testing.T) {
	root := t.TempDir()
	image := filepath.Join(root, "Film (1999).iso")
	if err := os.WriteFile(image, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if mode, err := ClassifyLibraryPath(image, root, "movies"); err != nil || mode != ModeSubtree {
		t.Errorf("movie library: %q, %v", mode, err)
	}
	if mode, err := ClassifyLibraryPath(image, root, "series"); err == nil {
		t.Errorf("series library: %q", mode)
	}
}
