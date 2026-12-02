package fsutil

import (
	"bytes"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/tools/filesystem"
)

func newMemoryMultipartFile(t *testing.T, content []byte, name string) *filesystem.File {
	t.Helper()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", name)
	if err != nil {
		t.Fatalf("failed to create multipart part: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("failed to write multipart content: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("failed to close multipart writer: %v", err)
	}

	req := httptest.NewRequest("POST", "/", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if err := req.ParseMultipartForm(1 << 20); err != nil {
		t.Fatalf("failed to parse multipart form: %v", err)
	}

	_, header, err := req.FormFile("file")
	if err != nil {
		t.Fatalf("failed to get multipart file header: %v", err)
	}

	return &filesystem.File{
		Reader: &filesystem.MultipartReader{Header: header},
		Name:   name,
	}
}

func newTmpfileMultipartFile(t *testing.T, content []byte) (*filesystem.File, string) {
	t.Helper()

	createdAfter := time.Now().Add(-time.Second)

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "menu.txt")
	if err != nil {
		t.Fatalf("failed to create multipart part: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("failed to write multipart content: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("failed to close multipart writer: %v", err)
	}

	req := httptest.NewRequest("POST", "/", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if err := req.ParseMultipartForm(0); err != nil {
		t.Fatalf("failed to parse multipart form: %v", err)
	}

	_, header, err := req.FormFile("file")
	if err != nil {
		t.Fatalf("failed to get multipart file header: %v", err)
	}

	f := &filesystem.File{
		Reader: &filesystem.MultipartReader{Header: header},
		Name:   "menu.txt",
	}

	matches, _ := filepath.Glob(filepath.Join(os.TempDir(), "multipart-*"))
	for _, m := range matches {
		info, statErr := os.Stat(m)
		if statErr == nil && info.ModTime().After(createdAfter) && info.Size() >= int64(len(content)) {
			return f, m
		}
	}
	t.Fatal("could not locate the spilled multipart temp file")
	return nil, ""
}
