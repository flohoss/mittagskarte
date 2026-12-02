package snapotter

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flohoss/mittagskarte/pkg/snapotter/api"
)

func newTestClient(t *testing.T, handler http.HandlerFunc) (*Client, *httptest.Server) {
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
	return client, server
}

func pngBytes(t *testing.T, width, height int) []byte {
	t.Helper()

	img := image.NewRGBA(image.Rect(0, 0, width, height))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("failed to encode png: %v", err)
	}
	return buf.Bytes()
}

func toolResponseJSON(t *testing.T, jobID, downloadURL string) map[string]any {
	t.Helper()

	return map[string]any{
		"jobId":       jobID,
		"downloadUrl": downloadURL,
	}
}

func writeJSON(t *testing.T, w http.ResponseWriter, v any) {
	t.Helper()

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		t.Errorf("failed to write response: %v", err)
	}
}

func TestImageToWebpDownloadsProcessedResult(t *testing.T) {
	t.Parallel()

	processed := pngBytes(t, 20, 10)
	client, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/api/v1/pipeline/execute"):
			writeJSON(t, w, toolResponseJSON(t, "job-1", r.Host+"/api/v1/download/job-1/menu.webp"))
		case strings.Contains(r.URL.Path, "/download"):
			_, _ = w.Write(processed)
		default:
			http.NotFound(w, r)
		}
	})

	source := writeTestImage(t, 40, 20)
	result, err := client.ImageToWebp(context.Background(), source)
	if err != nil {
		t.Fatalf("ImageToWebp returned error: %v", err)
	}
	if string(result.Data) != string(processed) {
		t.Fatal("expected processed image bytes to be returned")
	}
	if result.Name != "menu.webp" {
		t.Fatalf("unexpected result name, got %q", result.Name)
	}
	if result.Width != 20 || result.Height != 10 {
		t.Fatalf("unexpected dimensions, got %dx%d want 20x10", result.Width, result.Height)
	}
}

func TestImageToWebpRejectsUnexpectedPipelineResponse(t *testing.T) {
	t.Parallel()

	client, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"bad pipeline"}`))
	})

	if _, err := client.ImageToWebp(context.Background(), writeTestImage(t, 10, 10)); err == nil {
		t.Fatal("expected error for bad request, got nil")
	}
}

func TestImageToWebpReturnsErrorForMissingSource(t *testing.T) {
	t.Parallel()

	client, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})

	if _, err := client.ImageToWebp(context.Background(), filepath.Join(t.TempDir(), "missing.png")); err == nil {
		t.Fatal("expected error for missing source file, got nil")
	}
}

func TestPDFToPngPagesDownloadsEachPage(t *testing.T) {
	t.Parallel()

	pageOne := pngBytes(t, 30, 40)
	pageTwo := pngBytes(t, 30, 50)
	outputDir := t.TempDir()

	client, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/api/v1/tools/pdf/pdf-to-image"):
			writeJSON(t, w, func() map[string]any {
				base := toolResponseJSON(t, "pdf-job", r.Host+"/api/v1/download/pdf-job/all.zip")
				base["pages"] = []map[string]string{
					{"downloadUrl": r.Host + "/api/v1/download/pdf-job/page1.png"},
					{"downloadUrl": r.Host + "/api/v1/download/pdf-job/page2.png"},
				}
				return base
			}())
		case strings.HasSuffix(r.URL.Path, "page1.png"):
			_, _ = w.Write(pageOne)
		case strings.HasSuffix(r.URL.Path, "page2.png"):
			_, _ = w.Write(pageTwo)
		default:
			http.NotFound(w, r)
		}
	})

	pagePaths, err := client.PDFToPngPages(context.Background(), writeTestImage(t, 30, 40), outputDir, 300)
	if err != nil {
		t.Fatalf("PDFToPngPages returned error: %v", err)
	}
	if len(pagePaths) != 2 {
		t.Fatalf("expected 2 pages, got %d", len(pagePaths))
	}

	first, err := os.ReadFile(pagePaths[0])
	if err != nil {
		t.Fatalf("failed to read page: %v", err)
	}
	if string(first) != string(pageOne) {
		t.Fatal("unexpected page 1 content")
	}

	second, err := os.ReadFile(pagePaths[1])
	if err != nil {
		t.Fatalf("failed to read page: %v", err)
	}
	if string(second) != string(pageTwo) {
		t.Fatal("unexpected page 2 content")
	}
}

func TestPDFToPngPagesRejectsUnexpectedResponse(t *testing.T) {
	t.Parallel()

	client, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})

	if _, err := client.PDFToPngPages(context.Background(), writeTestImage(t, 10, 10), t.TempDir(), 300); err == nil {
		t.Fatal("expected error for server error, got nil")
	}
}

func TestStitchImagesVerticalWritesOutput(t *testing.T) {
	t.Parallel()

	stitched := pngBytes(t, 10, 90)
	outputPath := filepath.Join(t.TempDir(), "stitched.png")

	client, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/api/v1/tools/image/stitch"):
			writeJSON(t, w, toolResponseJSON(t, "stitch-job", r.Host+"/api/v1/download/stitch-job/out.png"))
		case strings.Contains(r.URL.Path, "/download"):
			_, _ = w.Write(stitched)
		default:
			http.NotFound(w, r)
		}
	})

	pages := []string{writeTestImage(t, 10, 40), writeTestImage(t, 10, 40)}
	if err := client.StitchImagesVertical(context.Background(), pages, outputPath); err != nil {
		t.Fatalf("StitchImagesVertical returned error: %v", err)
	}

	data, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("failed to read stitched output: %v", err)
	}
	if string(data) != string(stitched) {
		t.Fatal("unexpected stitched output content")
	}
}

func TestStitchImagesVerticalRejectsUnexpectedResponse(t *testing.T) {
	t.Parallel()

	client, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})

	pages := []string{writeTestImage(t, 10, 10)}
	if err := client.StitchImagesVertical(context.Background(), pages, filepath.Join(t.TempDir(), "out.png")); err == nil {
		t.Fatal("expected error for unauthorized response, got nil")
	}
}

func TestImageToWebpPreviewDownloadsResult(t *testing.T) {
	t.Parallel()

	preview := pngBytes(t, 4, 6)
	client, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(preview)
	})

	result, err := client.ImageToWebpPreview(
		context.Background(),
		bytes.NewReader(preview),
		"preview.png",
		int64(len(preview)),
		PortraitPreviewSettings,
	)
	if err != nil {
		t.Fatalf("ImageToWebpPreview returned error: %v", err)
	}
	if result.Name != "preview.webp" {
		t.Fatalf("unexpected preview name, got %q", result.Name)
	}
	if result.Width != 4 || result.Height != 6 {
		t.Fatalf("unexpected preview dimensions, got %dx%d", result.Width, result.Height)
	}
}

func TestDescribePipelineResponseFormatsBadRequest(t *testing.T) {
	t.Parallel()

	badRequest := api.ExecutePipelineBadRequest(api.Error{
		Error:   "validation failed",
		Details: api.NewOptString("settings.quality must be a number"),
	})
	got := describePipelineResponse(&badRequest)
	if !strings.Contains(got, "validation failed") {
		t.Fatalf("expected error text in %q", got)
	}
	if !strings.Contains(got, "settings.quality must be a number") {
		t.Fatalf("expected details in %q", got)
	}
}

func TestDescribePipelineResponseWithoutDetails(t *testing.T) {
	t.Parallel()

	badRequest := api.ExecutePipelineBadRequest(api.Error{Error: "boom"})
	got := describePipelineResponse(&badRequest)
	if strings.HasSuffix(got, " ()") {
		t.Fatalf("unexpected trailing details in %q", got)
	}
	if !strings.Contains(got, "boom") {
		t.Fatalf("expected error text in %q", got)
	}
}

func TestNewClientIsNilForInvalidURL(t *testing.T) {
	t.Parallel()

	parsed := url.URL{Scheme: "ht tp", Host: "invalid host"}
	if New(parsed, slog.New(slog.DiscardHandler)) != nil {
		t.Fatal("expected nil client for invalid URL, got non-nil")
	}
}
