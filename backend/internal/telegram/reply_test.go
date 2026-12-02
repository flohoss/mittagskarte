package telegram

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"sync"
	"testing"

	"github.com/go-telegram/bot"
)

type capturedMessage struct {
	method    string
	text      string
	parseMode string
}

func newStubBot(t *testing.T) (*bot.Bot, func() []capturedMessage) {
	t.Helper()

	var (
		mu       sync.Mutex
		captured []capturedMessage
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("failed to parse multipart form: %v", err)
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}

		mu.Lock()
		captured = append(captured, capturedMessage{
			method:    path.Base(r.URL.Path),
			text:      r.FormValue("text"),
			parseMode: r.FormValue("parse_mode"),
		})
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"result": map[string]any{
				"message_id": 1,
				"date":       1,
				"chat":       map[string]any{"id": 1, "type": "private"},
			},
		}); err != nil {
			t.Errorf("failed to write stub response: %v", err)
		}
	}))
	t.Cleanup(server.Close)

	b, err := bot.New("test-token", bot.WithServerURL(server.URL), bot.WithSkipGetMe())
	if err != nil {
		t.Fatalf("failed to create bot: %v", err)
	}

	return b, func() []capturedMessage {
		mu.Lock()
		defer mu.Unlock()
		return append([]capturedMessage(nil), captured...)
	}
}

func newTestHandler() *updateHandler {
	return &updateHandler{
		logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		pending: newPendingMedia(),
	}
}

func TestReplyRendersHTMLTags(t *testing.T) {
	t.Parallel()

	b, sent := newStubBot(t)
	newTestHandler().reply(context.Background(), b, 42, 7, menuReplyFor(nil))

	messages := sent()
	if len(messages) != 1 {
		t.Fatalf("expected 1 message, got %d", len(messages))
	}
	if messages[0].method != "sendMessage" {
		t.Fatalf("unexpected method, got %q", messages[0].method)
	}
	if messages[0].parseMode != "HTML" {
		t.Fatalf("expected parse_mode HTML so tags render, got %q", messages[0].parseMode)
	}
	if messages[0].text != replyMenuUpdated {
		t.Fatalf("unexpected text, got %q", messages[0].text)
	}
}

func TestEveryReplyWithTagsIsSentAsHTML(t *testing.T) {
	t.Parallel()

	replies := map[string]string{
		"replyMenuUpdated": replyMenuUpdated,
		"replyIntro":       replyIntro,
		"replyRegistered":  replyRegistered,
	}

	b, sent := newStubBot(t)
	h := newTestHandler()

	for name, reply := range replies {
		if !strings.Contains(reply, "<b>") {
			t.Fatalf("%s is expected to contain an HTML tag", name)
		}
		h.reply(context.Background(), b, 42, 7, reply)
	}

	for i, message := range sent() {
		if message.parseMode != "HTML" {
			t.Fatalf("reply %d sent without HTML parse mode, got %q", i, message.parseMode)
		}
	}
}
