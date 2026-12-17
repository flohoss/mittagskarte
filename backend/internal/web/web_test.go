package web

import (
	"errors"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mxschmitt/playwright-go"
)

func newTestWeb(t *testing.T) *Web {
	t.Helper()

	w, err := New()
	if err != nil {
		t.Skipf("playwright not available: %v", err)
	}
	t.Cleanup(w.Close)
	return w
}

func TestRunNavigatesAndReturnsPage(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html><body><h1>Menü vom {{date}}</h1></body></html>"))
	}))
	defer server.Close()

	w := newTestWeb(t)

	var heading string
	err := w.Run(server.URL, func(page playwright.Page) error {
		loc := page.Locator("h1")
		if err := loc.WaitFor(playwright.LocatorWaitForOptions{
			State:   playwright.WaitForSelectorStateVisible,
			Timeout: playwright.Float(5000),
		}); err != nil {
			return err
		}
		text, err := loc.TextContent()
		if err != nil {
			return err
		}
		heading = strings.TrimSpace(text)
		return nil
	})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if heading != "Menü vom {{date}}" {
		t.Fatalf("unexpected heading, got %q", heading)
	}
}

func TestRunPropagatesCallbackError(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html><body></body></html>"))
	}))
	defer server.Close()

	w := newTestWeb(t)

	want := "callback failed"
	if err := w.Run(server.URL, func(playwright.Page) error {
		return errors.New(want)
	}); err == nil || err.Error() != want {
		t.Fatalf("expected callback error %q, got %v", want, err)
	}
}

func TestRunReturnsErrorForHTTPStatus(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	w := newTestWeb(t)

	err := w.Run(server.URL, func(playwright.Page) error {
		t.Error("callback must not run for failing responses")
		return nil
	})
	if err == nil {
		t.Fatal("expected error for 404 response, got nil")
	}
	if !strings.Contains(err.Error(), "404") {
		t.Fatalf("error should mention the status, got %v", err)
	}
}

func TestRunReturnsErrorForUnreachableURL(t *testing.T) {
	w, err := New()
	if err != nil {
		t.Skipf("playwright not available: %v", err)
	}
	defer w.Close()

	err = w.Run("http://127.0.0.1:1/", func(playwright.Page) error {
		t.Error("callback must not run for unreachable URLs")
		return nil
	})
	if err == nil {
		t.Fatal("expected error for unreachable URL, got nil")
	}
	if !strings.Contains(err.Error(), "could not navigate") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestInitRelaunchesAfterDisconnect(t *testing.T) {
	t.Parallel()

	w := newTestWeb(t)

	if err := w.init(); err != nil {
		t.Fatalf("init returned error: %v", err)
	}
	if w.browser == nil || !w.browser.IsConnected() {
		t.Fatal("expected a connected browser after init")
	}

	w.mu.Lock()
	initBrowser := w.browser
	w.browserInitialized = false
	w.browser = nil
	w.mu.Unlock()
	_ = initBrowser

	if err := w.init(); err != nil {
		t.Fatalf("re-init returned error: %v", err)
	}
	w.mu.Lock()
	relaunched := w.browser != nil && w.browser.IsConnected()
	w.mu.Unlock()
	if !relaunched {
		t.Fatal("expected init to relaunch a browser when none is set")
	}
}

func TestCloseStopsPlaywrightAndAllowsReInitFailureDetection(t *testing.T) {
	w := newTestWeb(t)

	w.Close()

	w.mu.Lock()
	closedBrowser := w.browser
	initialized := w.browserInitialized
	w.mu.Unlock()

	if closedBrowser != nil {
		t.Fatal("expected browser to be nil after Close")
	}
	if initialized {
		t.Fatal("expected browserInitialized to be false after Close")
	}
	if err := w.init(); err == nil {
		t.Fatal("expected init to fail after Close stopped playwright, got nil")
	}
}

func TestRunScreenshotsAtDeviceScaleFactor(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><body><div id="menu" style="width:200px;height:100px">Menü</div></body></html>`))
	}))
	defer server.Close()

	shotPath := filepath.Join(t.TempDir(), "menu.png")
	w := newTestWeb(t)
	var cssWidth int

	err := w.Run(server.URL, func(page playwright.Page) error {
		locator := page.Locator("#menu")
		if err := locator.WaitFor(playwright.LocatorWaitForOptions{State: playwright.WaitForSelectorStateVisible}); err != nil {
			return err
		}
		box, err := locator.BoundingBox()
		if err != nil {
			return err
		}
		cssWidth = int(box.Width)
		_, err = locator.Screenshot(playwright.LocatorScreenshotOptions{
			Path: playwright.String(shotPath),
			Type: playwright.ScreenshotTypePng,
		})
		return err
	})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	file, err := os.Open(shotPath)
	if err != nil {
		t.Fatalf("screenshot missing: %v", err)
	}
	defer file.Close()

	config, err := png.DecodeConfig(file)
	if err != nil {
		t.Fatalf("failed to decode screenshot: %v", err)
	}
	if want := cssWidth * screenshotDeviceScaleFactor; config.Width != want {
		t.Fatalf("screenshot width, got %d want %d for %d CSS px", config.Width, want, cssWidth)
	}
}
