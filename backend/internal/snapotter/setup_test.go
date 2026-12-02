package snapotter

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/flohoss/mittagskarte/pkg/snapotter/api"
)

func newSetupClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	transport := newRetryTransport(server.Client())
	transport.sleep = func(context.Context, time.Duration) error { return nil }
	transport.attempts = 1

	apiClient, err := api.NewClient(server.URL, noAuth{}, api.WithClient(transport))
	if err != nil {
		t.Fatalf("failed to create api client: %v", err)
	}

	return &Client{
		api:    apiClient,
		logger: slog.New(slog.DiscardHandler),
	}
}

func featuresResponse(bundles map[string]string) map[string]any {
	list := make([]map[string]any, 0, len(bundles))
	for id, status := range bundles {
		list = append(list, map[string]any{"id": id, "status": status})
	}
	return map[string]any{"bundles": list}
}

func TestSetupAlreadyInstalledReturnsImmediately(t *testing.T) {
	t.Parallel()

	client := newSetupClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, featuresResponse(map[string]string{"face-detection": "installed"}))
	})

	if err := client.Setup(); err != nil {
		t.Fatalf("Setup returned error: %v", err)
	}
}

func TestSetupWithoutFaceDetectionBundle(t *testing.T) {
	t.Parallel()

	client := newSetupClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, featuresResponse(map[string]string{"ocr": "installed"}))
	})

	if err := client.Setup(); err != nil {
		t.Fatalf("Setup returned error: %v", err)
	}
}

func TestSetupInstallsAndPollsUntilInstalled(t *testing.T) {
	t.Parallel()

	var installs atomic.Int32
	client := newSetupClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/api/v1/admin/features/face-detection/install"):
			installs.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"jobId": "install-1"})
		default:
			status := "installing"
			if installs.Load() > 0 {
				status = "installed"
			}
			writeJSON(t, w, featuresResponse(map[string]string{"face-detection": status}))
		}
	})

	if err := client.Setup(); err != nil {
		t.Fatalf("Setup returned error: %v", err)
	}
	if got := installs.Load(); got != 1 {
		t.Fatalf("expected exactly one install call, got %d", got)
	}
}

func TestSetupFailsWhenInstallationFails(t *testing.T) {
	t.Parallel()

	var installs atomic.Int32
	client := newSetupClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/api/v1/admin/features/face-detection/install"):
			installs.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"jobId": "install-1"})
		default:
			status := "installing"
			if installs.Load() > 0 {
				status = "not_installed"
			}
			writeJSON(t, w, featuresResponse(map[string]string{"face-detection": status}))
		}
	})

	err := client.Setup()
	if err == nil {
		t.Fatal("expected installation failure, got nil")
	}
	if !strings.Contains(err.Error(), "installation failed") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSetupListFeaturesError(t *testing.T) {
	t.Parallel()

	client := newSetupClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})

	if err := client.Setup(); err == nil {
		t.Fatal("expected list features error, got nil")
	}
}

func TestSetupInstallUnexpectedResponse(t *testing.T) {
	t.Parallel()

	client := newSetupClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/api/v1/admin/features/face-detection/install"):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{"statusCode": 409, "error": "already installed"})
		default:
			writeJSON(t, w, featuresResponse(map[string]string{"face-detection": "not_installed"}))
		}
	})

	err := client.Setup()
	if err == nil {
		t.Fatal("expected install failure, got nil")
	}
	if !strings.Contains(err.Error(), "unexpected response") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSetupToleratesFailedPoll(t *testing.T) {
	t.Parallel()

	state := 0
	client := newSetupClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/install") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"jobId": "install-1"})
			return
		}
		state++
		switch {
		case state == 2:
			w.WriteHeader(http.StatusInternalServerError)
		default:
			writeJSON(t, w, featuresResponse(map[string]string{"face-detection": "installed"}))
		}
	})

	if err := client.Setup(); err != nil {
		t.Fatalf("Setup returned error: %v", err)
	}
}
