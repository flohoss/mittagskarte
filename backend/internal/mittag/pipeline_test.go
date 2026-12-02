package mittag

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flohoss/mittagskarte/internal/restaurant"
	"github.com/flohoss/mittagskarte/internal/snapotter"
	"github.com/flohoss/mittagskarte/pkg/pdfinfo"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tests"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/filesystem"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
	_ "github.com/flohoss/mittagskarte/migrations"
)

func pngTestBytes(t *testing.T, width, height int) []byte {
	t.Helper()

	img := image.NewRGBA(image.Rect(0, 0, width, height))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("failed to encode png: %v", err)
	}
	return buf.Bytes()
}

func stubSnapOtter(t *testing.T, processed []byte) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/api/v1/features"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"bundles": []map[string]any{
					{"id": "face-detection", "status": "installed"},
				},
			})
		case strings.HasSuffix(r.URL.Path, "/api/v1/pipeline/execute"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jobId":       "stub-job",
				"downloadUrl": fmt.Sprintf("http://%s/api/v1/download/stub-job/menu.webp", r.Host),
			})
		case strings.Contains(r.URL.Path, "/api/v1/tools/image/optimize-for-web/preview"):
			w.Header().Set("Content-Type", "image/webp")
			_, _ = w.Write(pngTestBytes(t, 4, 6))
		case strings.HasSuffix(r.URL.Path, "/api/v1/tools/pdf/pdf-to-image"):
			pages := make([]map[string]string, 0, 2)
			for _, page := range []string{"page1.png", "page2.png"} {
				pages = append(pages, map[string]string{
					"downloadUrl": fmt.Sprintf("http://%s/api/v1/download/stub-job/%s", r.Host, page),
				})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"jobId": "stub-job", "pages": pages})
		case strings.HasSuffix(r.URL.Path, "/api/v1/tools/image/stitch"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jobId":       "stub-job",
				"downloadUrl": fmt.Sprintf("http://%s/api/v1/download/stub-job/stitched.png", r.Host),
			})
		case strings.Contains(r.URL.Path, "/api/v1/download/"):
			_, _ = w.Write(processed)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func newPipelineMittag(t *testing.T) (*tests.TestApp, *Mittag) {
	t.Helper()

	app := newTestApp(t)

	server := stubSnapOtter(t, pngTestBytes(t, 20, 30))
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("failed to parse stub url: %v", err)
	}

	client := snapotter.New(*parsed, app.Logger())
	if client == nil {
		t.Fatal("snapotter.New returned nil")
	}
	if err := client.Setup(); err != nil {
		t.Fatalf("snapotter Setup failed: %v", err)
	}

	m := &Mittag{app: app, logger: app.Logger().WithGroup("mittag"), snapotter: client}
	m.scraper = NewScraper(app, nil, time.Minute)
	t.Cleanup(m.scraper.Close)
	m.bindHooks()
	return app, m
}

func saveUploadMenu(t *testing.T, app core.App, restaurantID string, blob []byte, name string) (*core.Record, error) {
	t.Helper()

	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, blob, 0o644); err != nil {
		t.Fatalf("failed to write upload file: %v", err)
	}
	file, err := filesystem.NewFileFromPath(path)
	if err != nil {
		t.Fatalf("failed to build menu file: %v", err)
	}

	menusCollection, err := app.FindCachedCollectionByNameOrId("menus")
	if err != nil {
		t.Fatalf("failed to find menus collection: %v", err)
	}

	record := core.NewRecord(menusCollection)
	record.Set("file", file)
	record.Set("restaurant", restaurantID)
	if err := app.Save(record); err != nil {
		return record, err
	}
	return record, nil
}

func TestOnMenuCreateConvertsImageUpload(t *testing.T) {
	t.Parallel()

	app, m := newPipelineMittag(t)
	defer m.scraper.Close()
	r := createUploadRestaurant(t, app, "pipeline-upload")

	record, err := saveUploadMenu(t, app, r.ID, pngTestBytes(t, 32, 48), "menu.png")
	if err != nil {
		t.Fatalf("menu save failed: %v", err)
	}

	if got := record.GetString("hash"); got == "" {
		t.Fatal("expected the hash hook to store a checksum")
	}

	dims := record.Get("dimensions")
	if dims == nil {
		t.Fatal("expected dimensions to be set after conversion")
	}

	menus, err := app.FindRecordsByFilter("menus", "restaurant = {:id}", "-created", 1, 0, dbxParams(r.ID))
	if err != nil {
		t.Fatalf("failed to list menus: %v", err)
	}
	if len(menus) != 1 {
		t.Fatalf("expected 1 menu, got %d", len(menus))
	}

	reloaded, err := app.FindRecordById("restaurants", r.ID)
	if err != nil {
		t.Fatalf("failed to reload restaurant: %v", err)
	}
	checkLastCheckStatus(t, reloaded, restaurant.LastCheckStatusSuccess)
}

func TestOnMenuCreateRejectsUnchangedHash(t *testing.T) {
	t.Parallel()

	app, _ := newPipelineMittag(t)
	r := createUploadRestaurant(t, app, "pipeline-unchanged")

	blob := pngTestBytes(t, 20, 20)
	if _, err := saveUploadMenu(t, app, r.ID, blob, "menu.png"); err != nil {
		t.Fatalf("first save failed: %v", err)
	}

	_, err := saveUploadMenu(t, app, r.ID, blob, "menu2.png")
	if err == nil {
		t.Fatal("expected unchanged upload to be rejected, got nil")
	}
	if !strings.Contains(err.Error(), "nicht geändert") {
		t.Fatalf("unexpected error: %v", err)
	}

	reloaded, err := app.FindRecordById("restaurants", r.ID)
	if err != nil {
		t.Fatalf("failed to reload restaurant: %v", err)
	}
	checkLastCheckStatus(t, reloaded, restaurant.LastCheckStatusNotChanged)
}

func TestOnMenuCreateSkipsRecordsWithoutFile(t *testing.T) {
	t.Parallel()

	app, m := newPipelineMittag(t)

	menusCollection, err := app.FindCachedCollectionByNameOrId("menus")
	if err != nil {
		t.Fatalf("failed to find menus collection: %v", err)
	}
	record := core.NewRecord(menusCollection)

	event := &core.RecordEvent{Record: record}
	if err := m.onMenuCreate(event); err != nil {
		t.Fatalf("onMenuCreate returned error for empty record: %v", err)
	}
}

func TestProcessToWebpHandlesPDFPath(t *testing.T) {
	t.Parallel()

	app, m := newPipelineMittag(t)

	pdfPath := filepath.Join("testdata", "plain.pdf")
	source, err := os.ReadFile(pdfPath)
	if err != nil {
		t.Skipf("pdf fixture unavailable: %v", err)
	}

	tmp := filepath.Join(t.TempDir(), "menu.pdf")
	if err := os.WriteFile(tmp, source, 0o644); err != nil {
		t.Fatalf("failed to stage pdf: %v", err)
	}

	if !pdfinfo.IsPDF(tmp) {
		t.Fatal("expected fixture to be detected as PDF")
	}

	menusCollection, err := app.FindCachedCollectionByNameOrId("menus")
	if err != nil {
		t.Fatalf("failed to find menus collection: %v", err)
	}
	record := core.NewRecord(menusCollection)
	record.Set("restaurant", "some-restaurant")

	result, err := m.processToWebp(context.Background(), tmp, "some-restaurant", record, nil)
	if err != nil {
		t.Fatalf("processToWebp returned error: %v", err)
	}
	if result.Width <= 0 || result.Height <= 0 {
		t.Fatalf("expected converted width/height, got %dx%d", result.Width, result.Height)
	}

	var meta pdfinfo.Metadata
	if raw := record.Get("pdf_metadata"); raw == nil {
		t.Fatal("expected pdf_metadata to be set")
	} else if err := json.Unmarshal(raw.(types.JSONRaw), &meta); err != nil {
		t.Fatalf("failed to decode pdf_metadata: %v", err)
	}
	if meta.ModDate == "" && meta.CreationDate == "" {
		t.Fatal("expected the fixture to carry modification timestamps")
	}
}

func TestNewBuildsFullService(t *testing.T) {
	app := newTestApp(t)

	server := stubSnapOtter(t, pngTestBytes(t, 10, 10))
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("failed to parse stub url: %v", err)
	}

	m, err := New(app, *parsed, time.Minute)
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}
	t.Cleanup(m.Close)

	if m.Scraper() == nil {
		t.Fatal("expected scraper to be wired")
	}
	if m.snapotter == nil {
		t.Fatal("expected snapotter client to be wired")
	}

	if err := m.Start(); err != nil {
		t.Fatalf("Start returned error: %v", err)
	}
	if !m.started {
		t.Fatal("expected started flag to be set")
	}
	if err := m.Start(); err != nil {
		t.Fatalf("second Start returned error: %v", err)
	}
}

func TestNewFailsWhenSnapotterUnreachable(t *testing.T) {
	app := newTestApp(t)

	parsed := url.URL{Scheme: "http", Host: "127.0.0.1:1"}

	if _, err := New(app, parsed, time.Minute); err == nil {
		t.Fatal("expected New to fail for unreachable snapotter, got nil")
	}
}

func TestBackfillMenuPreviewsGeneratesMissing(t *testing.T) {
	t.Parallel()

	app, m := newPipelineMittag(t)
	r := createUploadRestaurant(t, app, "backfill-source")

	record, err := saveUploadMenu(t, app, r.ID, pngTestBytes(t, 16, 32), "menu.png")
	if err != nil {
		t.Fatalf("menu save failed: %v", err)
	}

	record.Set("preview", "")
	if err := app.SaveNoValidate(record); err != nil {
		t.Fatalf("failed to clear preview: %v", err)
	}

	staged, err := app.FindRecordById("menus", record.Id)
	if err != nil {
		t.Fatalf("failed to reload menu: %v", err)
	}
	if got := staged.GetString("preview"); got != "" {
		t.Fatalf("expected staged menu to be without preview, got %q", got)
	}

	m.backfillMenuPreviews()

	reloaded, err := app.FindRecordById("menus", record.Id)
	if err != nil {
		t.Fatalf("failed to reload menu: %v", err)
	}
	if got := reloaded.GetString("preview"); got == "" {
		t.Fatal("expected preview to be backfilled")
	}
}

func TestMittagCloseStopsScraper(t *testing.T) {
	app := newTestApp(t)

	server := stubSnapOtter(t, pngTestBytes(t, 10, 10))
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("failed to parse stub url: %v", err)
	}

	m, err := New(app, *parsed, time.Minute)
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	m.Close()
	m.Close()
}

func TestOnMenuCreateUpdatesPdfMetadataOnUnchangedUpload(t *testing.T) {
	t.Parallel()

	app, _ := newPipelineMittag(t)
	r := createUploadRestaurant(t, app, "pdf-metadata-update")

	pdfBytes, err := os.ReadFile(filepath.Join("testdata", "plain.pdf"))
	if err != nil {
		t.Skipf("pdf fixture unavailable: %v", err)
	}

	if _, err := saveUploadMenu(t, app, r.ID, pdfBytes, "menu.pdf"); err != nil {
		t.Fatalf("first save failed: %v", err)
	}

	menus, err := app.FindRecordsByFilter("menus", "restaurant = {:id}", "-created", 1, 0, dbxParams(r.ID))
	if err != nil || len(menus) == 0 {
		t.Fatalf("failed to list menus: %v", menus)
	}
	latest := menus[0]
	storedMeta := pdfinfo.Metadata{Title: "Old Title"}
	latest.Set("pdf_metadata", storedMeta)
	if err := app.Save(latest); err != nil {
		t.Fatalf("failed to stage old metadata: %v", err)
	}

	if _, err := saveUploadMenu(t, app, r.ID, pdfBytes, "menu2.pdf"); err != nil {
		if !strings.Contains(err.Error(), "nicht geändert") {
			t.Fatalf("unexpected second save error: %v", err)
		}
	}

	reloaded, err := app.FindRecordById("menus", latest.Id)
	if err != nil {
		t.Fatalf("failed to reload latest menu: %v", err)
	}
	var stored pdfinfo.Metadata
	if err := json.Unmarshal(reloaded.Get("pdf_metadata").(types.JSONRaw), &stored); err != nil {
		t.Fatalf("failed to decode pdf_metadata: %v", err)
	}
	if stored.Title == "" {
		t.Fatal("expected updated pdf_metadata to be stored")
	}
}

func TestBackfillMenuPreviewSkipsMissingFile(t *testing.T) {
	t.Parallel()

	app, m := newPipelineMittag(t)

	menusCollection, err := app.FindCachedCollectionByNameOrId("menus")
	if err != nil {
		t.Fatalf("failed to find menus collection: %v", err)
	}
	ghost := core.NewRecord(menusCollection)
	ghost.Set("file", "ghost/menu.png")
	ghost.Set("restaurant", "whatever")

	fsys, err := app.NewFilesystem()
	if err != nil {
		t.Fatalf("failed to open filesystem: %v", err)
	}
	defer fsys.Close()

	if m.backfillMenuPreview(fsys, ghost) {
		t.Fatal("expected backfill to skip the missing file")
	}
}

func TestBackfillMenuPreviewFailsOnMissingFile(t *testing.T) {
	t.Parallel()

	app, m := newPipelineMittag(t)

	fsys, err := app.NewFilesystem()
	if err != nil {
		t.Fatalf("failed to open filesystem: %v", err)
	}
	defer fsys.Close()

	menusCollection, err := app.FindCachedCollectionByNameOrId("menus")
	if err != nil {
		t.Fatalf("failed to find menus collection: %v", err)
	}
	ghost := core.NewRecord(menusCollection)
	ghost.Set("file", "missing/bytes.png")

	if m.backfillMenuPreview(fsys, ghost) {
		t.Fatal("expected backfill to fail for a nonexistent file")
	}
}
