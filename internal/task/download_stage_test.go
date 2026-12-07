package task

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestDownloadStageDoesNotAdoptMediaForDifferentCID(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"result.mp4", "44-video-80-7-0.bin"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("older CID"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	stage, err := pageDownloadStage(root, ".", ".mp4", 45)
	if err != nil || stage != "result-45.mp4" {
		t.Fatalf("unexpected stage %q: %v", stage, err)
	}
	if _, err := root.Stat(stage); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("previous CID was adopted: %v", err)
	}
	if _, err := root.Stat("result.mp4"); err != nil {
		t.Fatalf("previous stage was removed: %v", err)
	}
}
