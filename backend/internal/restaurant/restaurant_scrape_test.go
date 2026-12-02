package restaurant

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/flohoss/mittagskarte/internal/web"

	"github.com/mxschmitt/playwright-go"
)

func newScrapeWeb(t *testing.T) *web.Web {
	t.Helper()

	w, err := web.New()
	if err != nil {
		t.Skipf("playwright not available: %v", err)
	}
	t.Cleanup(w.Close)
	return w
}

func TestSlugify(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		value string
		want  string
	}{
		{name: "simple", value: "Gasthaus zum Lamm", want: "gasthaus-zum-lamm"},
		{name: "umlauts", value: "Café Käser", want: "cafe-kaser"},
		{name: "special characters", value: "Ristorante \"Da Mamma\"!", want: "ristorante-da-mamma"},
		{name: "trimmed and collapsed", value: "  Zwei   Worte  ", want: "zwei-worte"},
		{name: "empty", value: "", want: ""},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := Slugify(tc.value); got != tc.want {
				t.Fatalf("Slugify(%q) = %q, want %q", tc.value, got, tc.want)
			}
		})
	}
}

func TestScrapeRequiresWebsite(t *testing.T) {
	t.Parallel()

	w, err := web.New()
	if err != nil {
		t.Skipf("playwright not available: %v", err)
	}
	defer w.Close()

	r := &Restaurant{Name: "Gasthaus", Website: ""}
	if _, err := r.Scrape(filepath.Join(t.TempDir(), "menu.png"), w, slog.New(slog.DiscardHandler)); err == nil {
		t.Fatal("expected error for empty website, got nil")
	}
}

func TestScrapeScreenshotLocator(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<!DOCTYPE html><html><body><h1 id="karten-text">Tagesmenü vom 12.03.</h1></body></html>`))
	}))
	defer server.Close()

	w := newScrapeWeb(t)
	downloadPath := filepath.Join(t.TempDir(), "menu.png")

	r := &Restaurant{
		Name:        "Gasthaus",
		Website:     server.URL,
		ContentType: "html",
		Navigate: []Selector{
			{Locator: "#karten-text"},
		},
	}

	got, err := r.Scrape(downloadPath, w, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("Scrape returned error: %v", err)
	}
	if got != downloadPath {
		t.Fatalf("unexpected path, got %q want %q", got, downloadPath)
	}

	data, err := os.ReadFile(got)
	if err != nil {
		t.Fatalf("failed to read screenshot: %v", err)
	}
	if !strings.Contains(string(data[:min(len(data), 8)]), "PNG") {
		t.Fatalf("expected a PNG screenshot, got %d bytes: %q", len(data), string(data[:min(len(data), 16)]))
	}
}

func TestScrapeScreenshotFullPage(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<!DOCTYPE html><html><body><p>Total speisekarte</p></body></html>`))
	}))
	defer server.Close()

	w := newScrapeWeb(t)
	downloadPath := filepath.Join(t.TempDir(), "menu.png")

	r := &Restaurant{
		Name:        "Gasthaus",
		Website:     server.URL,
		ContentType: "html",
		Navigate: []Selector{
			{Locator: ""},
		},
	}

	got, err := r.Scrape(downloadPath, w, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("Scrape returned error: %v", err)
	}
	data, err := os.ReadFile(got)
	if err != nil {
		t.Fatalf("failed to read screenshot: %v", err)
	}
	if len(data) < 8 || string(data[:8]) != "\x89PNG\r\n\x1a\n" {
		t.Fatalf("expected a full page PNG screenshot, got %d bytes", len(data))
	}
}

func TestScrapeInjectsStyleBeforeScreenshot(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<!DOCTYPE html><html><body><div id="karte">Menütext.</div></body></html>`))
	}))
	defer server.Close()

	w := newScrapeWeb(t)
	downloadPath := filepath.Join(t.TempDir(), "menu.png")

	r := &Restaurant{
		Name:        "Gasthaus",
		Website:     server.URL,
		ContentType: "html",
		Navigate: []Selector{
			{Locator: "#karte", Style: "#karte{color:red}"},
		},
	}

	if _, err := r.Scrape(downloadPath, w, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("Scrape with style returned error: %v", err)
	}
}

func TestScrapeReturnsErrorForUnsupportedContentType(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html><body>x</body></html>"))
	}))
	defer server.Close()

	w := newScrapeWeb(t)

	r := &Restaurant{
		Name:        "Gasthaus",
		Website:     server.URL,
		ContentType: "binary",
		Navigate: []Selector{
			{Locator: "#missing", Attribute: ""},
		},
	}

	if _, err := r.Scrape(filepath.Join(t.TempDir(), "menu.png"), w, slog.New(slog.DiscardHandler)); err == nil {
		t.Fatal("expected error for non-html content without attribute, got nil")
	}
}

func TestScrapeAttributeDownload(t *testing.T) {
	t.Parallel()

	menuBytes := []byte("menu image bytes")
	var serverURL atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/karte.png" {
			_, _ = w.Write(menuBytes)
			return
		}
		_, _ = w.Write([]byte("<!DOCTYPE html><html><body><img id=\"karte\" src=\"" + serverURL.Load().(string) + "/karte.png\"></body></html>"))
	}))
	defer server.Close()
	serverURL.Store(server.URL)

	w := newScrapeWeb(t)
	downloadPath := filepath.Join(t.TempDir(), "menu.png")

	r := &Restaurant{
		Name:        "Gasthaus",
		Website:     server.URL,
		ContentType: "html-image",
		Navigate: []Selector{
			{Locator: "#karte", Attribute: "src"},
		},
	}

	got, err := r.Scrape(downloadPath, w, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("Scrape returned error: %v", err)
	}
	data, err := os.ReadFile(got)
	if err != nil {
		t.Fatalf("failed to read downloaded file: %v", err)
	}
	if string(data) != string(menuBytes) {
		t.Fatalf("unexpected downloaded content, got %q", string(data))
	}
}

func TestScrapeMissingAttributeFails(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<!DOCTYPE html><html><body><img id="karte"></body></html>`))
	}))
	defer server.Close()

	w := newScrapeWeb(t)

	r := &Restaurant{
		Name:        "Gasthaus",
		Website:     server.URL,
		ContentType: "html-image",
		Navigate: []Selector{
			{Locator: "#karte", Attribute: "data-missing"},
		},
	}

	if _, err := r.Scrape(filepath.Join(t.TempDir(), "menu.png"), w, slog.New(slog.DiscardHandler)); err == nil {
		t.Fatal("expected error for missing attribute, got nil")
	}
}

func TestScrapeUnreachableWebsiteFails(t *testing.T) {
	w, err := web.New()
	if err != nil {
		t.Skipf("playwright not available: %v", err)
	}
	defer w.Close()

	r := &Restaurant{
		Name:        "Gasthaus",
		Website:     "http://127.0.0.1:1/",
		ContentType: "html",
		Navigate:    []Selector{{Locator: "#karte"}},
	}

	if _, err := r.Scrape(filepath.Join(t.TempDir(), "menu.png"), w, slog.New(slog.DiscardHandler)); err == nil {
		t.Fatal("expected error for unreachable website, got nil")
	}
}

var _ = playwright.Page(nil)
