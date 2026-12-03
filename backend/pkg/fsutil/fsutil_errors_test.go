package fsutil

import (
	"mime/multipart"
	"os"
	"path/filepath"
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/tools/filesystem"
)

func TestLocalPathCreateError(t *testing.T) {
	t.Parallel()

	// A regular file as target dir makes os.Create fail with ENOTDIR, which is
	// reliable even when running as root (root ignores permission bits).
	file := filepath.Join(t.TempDir(), "regular")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatalf("failed to create regular file: %v", err)
	}

	f := newMemoryMultipartFile(t, []byte("menu"), "menu.webp")

	path, cleanup, err := LocalPath(f, file)
	if err == nil {
		if cleanup != nil {
			cleanup()
		}
		t.Fatal("expected create error, got nil")
	}
	if path != "" {
		t.Fatalf("unexpected path %q", path)
	}
	if cleanup != nil {
		t.Fatal("unexpected cleanup function on error")
	}
}

func TestLocalPathOpenError(t *testing.T) {
	t.Parallel()

	f := &filesystem.File{
		Reader: &filesystem.MultipartReader{Header: &multipart.FileHeader{Filename: "menu.txt"}},
		Name:   "menu.txt",
	}

	_, cleanup, err := LocalPath(f, t.TempDir())
	if err == nil {
		t.Fatal("expected open error, got nil")
	}
	if cleanup != nil {
		t.Fatal("expected nil cleanup on open error")
	}
}

func TestLocalPathCopyError(t *testing.T) {
	t.Parallel()

	f, spillPath := newTmpfileMultipartFile(t, []byte("menu bytes with enough payload to trigger disk spilling"))

	if err := os.Remove(spillPath); err != nil {
		t.Fatalf("failed to remove spill temp file: %v", err)
	}
	if err := os.Mkdir(spillPath, 0o755); err != nil {
		t.Fatalf("failed to place directory at spill path: %v", err)
	}

	_, cleanup, err := LocalPath(f, t.TempDir())
	if err == nil {
		t.Fatal("expected copy error, got nil")
	}
	if cleanup != nil {
		t.Fatal("expected nil cleanup on copy error")
	}
}
