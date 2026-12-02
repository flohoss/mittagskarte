package snapotter

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

func newClientForServer(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("failed to parse server url: %v", err)
	}

	client := New(*parsed, slog.New(slog.DiscardHandler))
	if client == nil {
		t.Fatal("New returned nil client")
	}
	return client
}

func writeResult(t *testing.T, w http.ResponseWriter, value map[string]any) {
	t.Helper()

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		t.Errorf("failed to write response: %v", err)
	}
}

func TestImageToWebpMissingJobID(t *testing.T) {
	t.Parallel()

	client := newClientForServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/api/v1/pipeline/execute") {
			writeResult(t, w, map[string]any{"downloadUrl": r.Host + "/api/v1/download/j/out.webp"})
			return
		}
		http.NotFound(w, r)
	})

	if _, err := client.ImageToWebp(context.Background(), writeTestImage(t, 10, 10)); err == nil {
		t.Fatal("expected error for missing job id, got nil")
	} else if !strings.Contains(err.Error(), "no job id") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestImageToWebpMissingDownloadURL(t *testing.T) {
	t.Parallel()

	client := newClientForServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/api/v1/pipeline/execute") {
			writeResult(t, w, map[string]any{"jobId": "job-1"})
			return
		}
		http.NotFound(w, r)
	})

	if _, err := client.ImageToWebp(context.Background(), writeTestImage(t, 10, 10)); err == nil {
		t.Fatal("expected error for missing download url, got nil")
	} else if !strings.Contains(err.Error(), "no download url") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDownloadFailsWhenServerError(t *testing.T) {
	t.Parallel()

	client := newClientForServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/download/") {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/api/v1/pipeline/execute") {
			writeResult(t, w, map[string]any{"jobId": "job-1", "downloadUrl": r.Host + "/api/v1/download/j/out.webp"})
			return
		}
		http.NotFound(w, r)
	})

	if _, err := client.ImageToWebp(context.Background(), writeTestImage(t, 10, 10)); err == nil {
		t.Fatal("expected error for failing download, got nil")
	}
}

func TestPDFToPngPagesMissingJobID(t *testing.T) {
	t.Parallel()

	client := newClientForServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/api/v1/tools/pdf/pdf-to-image") {
			writeResult(t, w, map[string]any{
				"pages": []map[string]string{{"downloadUrl": r.Host + "/api/v1/download/j/p.png"}},
			})
			return
		}
		http.NotFound(w, r)
	})

	if _, err := client.PDFToPngPages(context.Background(), writeTestImage(t, 10, 10), t.TempDir(), 300); err == nil {
		t.Fatal("expected error for missing job id, got nil")
	}
}

func TestPDFToPngPagesPageMissingDownloadURL(t *testing.T) {
	t.Parallel()

	client := newClientForServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/api/v1/tools/pdf/pdf-to-image") {
			writeResult(t, w, map[string]any{
				"jobId": "job-1",
				"pages": []map[string]string{{}},
			})
			return
		}
		http.NotFound(w, r)
	})

	if _, err := client.PDFToPngPages(context.Background(), writeTestImage(t, 10, 10), t.TempDir(), 300); err == nil {
		t.Fatal("expected error for page without download url, got nil")
	} else if !strings.Contains(err.Error(), "returned no download url") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestPDFToPngPagesPageDownloadFails(t *testing.T) {
	t.Parallel()

	client := newClientForServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/api/v1/tools/pdf/pdf-to-image") {
			writeResult(t, w, map[string]any{
				"jobId": "job-1",
				"pages": []map[string]string{{"downloadUrl": r.Host + "/api/v1/download/j/p1.png"}},
			})
			return
		}
		if strings.Contains(r.URL.Path, "/download/") {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		http.NotFound(w, r)
	})

	if _, err := client.PDFToPngPages(context.Background(), writeTestImage(t, 10, 10), t.TempDir(), 300); err == nil {
		t.Fatal("expected error for failing page download, got nil")
	} else if !strings.Contains(err.Error(), "download page") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestStitchImagesMissingJobID(t *testing.T) {
	t.Parallel()

	client := newClientForServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/api/v1/tools/image/stitch") {
			writeResult(t, w, map[string]any{"downloadUrl": r.Host + "/api/v1/download/j/out.png"})
			return
		}
		http.NotFound(w, r)
	})

	pages := []string{writeTestImage(t, 10, 10)}
	if err := client.StitchImagesVertical(context.Background(), pages, "/tmp/stitch-out.png"); err == nil {
		t.Fatal("expected error for missing job id, got nil")
	} else if !strings.Contains(err.Error(), "no job id") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestStitchImagesFailingDownload(t *testing.T) {
	t.Parallel()

	client := newClientForServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/api/v1/tools/image/stitch") {
			writeResult(t, w, map[string]any{"jobId": "j", "downloadUrl": r.Host + "/api/v1/download/j/out.png"})
			return
		}
		if strings.Contains(r.URL.Path, "/download/") {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		http.NotFound(w, r)
	})

	pages := []string{writeTestImage(t, 10, 10)}
	if err := client.StitchImagesVertical(context.Background(), pages, filepathInTemp(t, "out.png")); err == nil {
		t.Fatal("expected error for failing download, got nil")
	}
}

func TestImageToWebpPreviewUnexpectedResponse(t *testing.T) {
	t.Parallel()

	client := newClientForServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})

	if _, err := client.ImageToWebpPreview(
		context.Background(),
		strings.NewReader("image data"),
		"preview.png",
		10,
		PortraitPreviewSettings,
	); err == nil {
		t.Fatal("expected error for server error, got nil")
	} else if !strings.Contains(err.Error(), "preview request") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func filepathInTemp(t *testing.T, name string) string {
	t.Helper()
	return filepath.Join(t.TempDir(), name)
}

func TestDownloadBytesUnexpectedResponseType(t *testing.T) {
	t.Parallel()

	client := newClientForServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/download/") {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"no such job"}`))
			return
		}
		http.NotFound(w, r)
	})

	if _, err := client.downloadBytes(context.Background(), "job-1", "out.webp"); err == nil {
		t.Fatal("expected error for unexpected download response, got nil")
	}
}

func TestStitchImagesMissingDownloadURL(t *testing.T) {
	t.Parallel()

	client := newClientForServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/api/v1/tools/image/stitch") {
			writeResult(t, w, map[string]any{"jobId": "job-1"})
			return
		}
		http.NotFound(w, r)
	})

	pages := []string{writeTestImage(t, 10, 10)}
	if err := client.StitchImagesVertical(context.Background(), pages, filepathInTemp(t, "out.png")); err == nil {
		t.Fatal("expected error for missing download url, got nil")
	} else if !strings.Contains(err.Error(), "no download url") {
		t.Fatalf("unexpected error: %v", err)
	}
}
