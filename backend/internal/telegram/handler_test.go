package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flohoss/mittagskarte/internal/mittag"
	"github.com/flohoss/mittagskarte/internal/restaurant"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tests"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/filesystem"
	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	_ "github.com/flohoss/mittagskarte/migrations"
)

func TestTelegramMedia(t *testing.T) {
	t.Parallel()

	t.Run("largest photo size wins", func(t *testing.T) {
		t.Parallel()

		msg := &models.Message{
			Photo: []models.PhotoSize{
				{FileID: "small", Width: 100, Height: 100},
				{FileID: "medium", Width: 320, Height: 320},
				{FileID: "large", Width: 800, Height: 800},
			},
		}

		kind, fileID, err := telegramMedia(msg)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if kind != telegramMediaImage {
			t.Fatalf("unexpected kind, got %q", kind)
		}
		if fileID != "large" {
			t.Fatalf("unexpected fileID, got %q want %q", fileID, "large")
		}
	})

	t.Run("pdf document", func(t *testing.T) {
		t.Parallel()

		msg := &models.Message{
			Document: &models.Document{FileID: "doc1", MimeType: "application/pdf"},
		}

		kind, fileID, err := telegramMedia(msg)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if kind != telegramMediaPDF {
			t.Fatalf("unexpected kind, got %q", kind)
		}
		if fileID != "doc1" {
			t.Fatalf("unexpected fileID, got %q", fileID)
		}
	})

	t.Run("image document", func(t *testing.T) {
		t.Parallel()

		msg := &models.Message{
			Document: &models.Document{FileID: "doc2", MimeType: "image/png"},
		}

		kind, fileID, err := telegramMedia(msg)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if kind != telegramMediaImage {
			t.Fatalf("unexpected kind, got %q", kind)
		}
		if fileID != "doc2" {
			t.Fatalf("unexpected fileID, got %q", fileID)
		}
	})

	t.Run("unsupported document", func(t *testing.T) {
		t.Parallel()

		msg := &models.Message{
			Document: &models.Document{FileID: "doc3", MimeType: "application/zip"},
		}

		if _, _, err := telegramMedia(msg); err == nil {
			t.Fatal("expected error for unsupported document, got nil")
		}
	})

	t.Run("text only message", func(t *testing.T) {
		t.Parallel()

		msg := &models.Message{Text: "hello"}

		if _, _, err := telegramMedia(msg); err == nil {
			t.Fatal("expected error for text message, got nil")
		}
	})
}

func TestMediaKindDocumentMimeTypePrefix(t *testing.T) {
	t.Parallel()

	msg := &models.Message{
		Document: &models.Document{FileID: "doc4", MimeType: "image/jpeg"},
	}

	kind, fileID, err := telegramMedia(msg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if kind != telegramMediaImage || fileID != "doc4" {
		t.Fatalf("unexpected result: kind=%q fileID=%q", kind, fileID)
	}
}

func TestMenuReplyFor(t *testing.T) {
	t.Parallel()

	if got := menuReplyFor(nil); got != replyMenuUpdated {
		t.Fatalf("unexpected reply for success, got %q", got)
	}
	if got := menuReplyFor(restaurant.ErrMenuUnchanged); got != replyMenuUnchanged {
		t.Fatalf("unexpected reply for unchanged, got %q", got)
	}
	if got := menuReplyFor(errors.New("boom")); got != replyMenuFailed {
		t.Fatalf("unexpected reply for failure, got %q", got)
	}
}

func newJSONStubBot(t *testing.T) (*bot.Bot, func() []string) {
	t.Helper()

	var (
		mu      sync.Mutex
		methods []string
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		methods = append(methods, path.Base(r.URL.Path))
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": true})
	}))
	t.Cleanup(server.Close)

	b, err := bot.New("test-token", bot.WithServerURL(server.URL), bot.WithSkipGetMe())
	if err != nil {
		t.Fatalf("failed to create bot: %v", err)
	}
	return b, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), methods...)
	}
}

func TestCallbackChat(t *testing.T) {
	t.Parallel()

	accessible := models.MaybeInaccessibleMessage{
		Type: models.MaybeInaccessibleMessageTypeMessage,
		Message: &models.Message{
			ID: 77,
			Chat: models.Chat{
				ID:   4242,
				Type: models.ChatTypePrivate,
			},
		},
	}

	chat, ref, ok := callbackChat(&models.CallbackQuery{Message: accessible})
	if !ok {
		t.Fatal("expected accessible message to resolve")
	}
	if chat.ID != 4242 || ref.ID != 77 {
		t.Fatalf("unexpected chat/ref, got chat=%d ref=%d", chat.ID, ref.ID)
	}

	inaccessible := models.MaybeInaccessibleMessage{
		Type: models.MaybeInaccessibleMessageTypeInaccessibleMessage,
		InaccessibleMessage: &models.InaccessibleMessage{
			Chat: models.Chat{ID: 9, Type: models.ChatTypePrivate},
		},
	}

	chat, ref, ok = callbackChat(&models.CallbackQuery{Message: inaccessible})
	if !ok {
		t.Fatal("expected inaccessible message to resolve")
	}
	if chat.ID != 9 || ref.ID != 0 {
		t.Fatalf("unexpected chat/ref, got chat=%d ref=%d", chat.ID, ref.ID)
	}

	if _, _, ok := callbackChat(&models.CallbackQuery{}); ok {
		t.Fatal("expected unknown message type to fail")
	}
}

func TestPendingMediaCleanupExpiredEntries(t *testing.T) {
	t.Parallel()

	pending := newPendingMedia()
	pending.store(5, telegramMediaPDF, "old")

	pending.mu.Lock()
	pending.entries[5] = pendingEntry{
		fileID:   "old",
		kind:     telegramMediaPDF,
		expireAt: time.Now().Add(-pendingTTL - 1),
	}
	pending.mu.Unlock()

	if _, _, err := pending.take(5); err == nil {
		t.Fatal("expected expired entry to be discarded, got nil error")
	}
}

func TestIntroAndChatIDHTML(t *testing.T) {
	t.Parallel()

	if got := introHTML(1234); got == "" {
		t.Fatal("introHTML must not be empty")
	}
	if got := chatIDHTML(1234); got != "<code>1234</code>" {
		t.Fatalf("unexpected chatIDHTML, got %q", got)
	}
	if introHTML(7) == chatIDHTML(7) {
		t.Fatal("intro must be longer than plain chat id")
	}
}

func TestCopyIDMarkup(t *testing.T) {
	t.Parallel()

	markup := copyIDMarkup(42)
	if len(markup.InlineKeyboard) != 1 || len(markup.InlineKeyboard[0]) != 1 {
		t.Fatalf("unexpected markup structure: %+v", markup)
	}
	if markup.InlineKeyboard[0][0].Text != replyCopyID {
		t.Fatalf("unexpected button text, got %q", markup.InlineKeyboard[0][0].Text)
	}
	if markup.InlineKeyboard[0][0].CopyText == nil || markup.InlineKeyboard[0][0].CopyText.Text != "42" {
		t.Fatalf("unexpected copy text: %+v", markup.InlineKeyboard[0][0].CopyText)
	}
}

func TestReplyBindingErrorVariants(t *testing.T) {
	t.Parallel()

	b, sent := newStubBot(t)
	h := newTestHandler()

	h.replyBindingError(context.Background(), b, 1, 0, errChatInactive)
	h.replyBindingError(context.Background(), b, 1, 0, errChatNotBound)
	h.replyBindingError(context.Background(), b, 1, 0, io.EOF)

	messages := sent()
	if len(messages) != 3 {
		t.Fatalf("expected 3 replies, got %d", len(messages))
	}
	if messages[0].text != replyInactive {
		t.Fatalf("expected inactive reply, got %q", messages[0].text)
	}
	if messages[1].text != replyNotBound {
		t.Fatalf("expected not bound reply, got %q", messages[1].text)
	}
	if messages[2].text != replyMenuFailed {
		t.Fatalf("expected fallback reply, got %q", messages[2].text)
	}
}

func TestSendChatIDUsesCopyMarkup(t *testing.T) {
	t.Parallel()

	b, sent := newStubBot(t)
	newTestHandler().sendChatID(context.Background(), b, 55)

	messages := sent()
	if len(messages) != 1 {
		t.Fatalf("expected 1 message, got %d", len(messages))
	}
	if messages[0].text != chatIDHTML(55) {
		t.Fatalf("unexpected text, got %q", messages[0].text)
	}
}

func TestGreetRepliesForBoundAndUnboundChats(t *testing.T) {
	t.Parallel()

	app := newTestApp(t)
	bindRestaurant := createRestaurant(t, app, "greet-upload", restaurant.MethodUpload)
	bindChat(t, app, 100, bindRestaurant.Id)
	bindChat(t, app, 200, bindRestaurant.Id)
	bindChat(t, app, 300, bindRestaurant.Id)

	inactive, err := app.FindRecordById("telegram_chats", func() string {
		records, findErr := app.FindRecordsByFilter("telegram_chats", "chat_id = {:id}", "", 1, 0, dbx.Params{"id": int64(200)})
		if findErr != nil || len(records) == 0 {
			t.Fatalf("failed to find chat record: %v", findErr)
		}
		return records[0].Id
	}())
	if err != nil {
		t.Fatalf("failed to load chat record: %v", err)
	}
	inactive.Set(activeField, false)
	if err := app.Save(inactive); err != nil {
		t.Fatalf("failed to deactivate chat: %v", err)
	}

	b, sent := newStubBot(t)
	h := &updateHandler{
		logger:  app.Logger(),
		pending: newPendingMedia(),
		links:   &chatLinks{app: app},
	}

	h.greet(context.Background(), b, 100, 0)
	h.greet(context.Background(), b, 200, 0)
	h.greet(context.Background(), b, 999, 0)

	messages := sent()
	if len(messages) != 3 {
		t.Fatalf("expected 3 greetings, got %d", len(messages))
	}
	if messages[0].text != replyRegistered {
		t.Fatalf("expected registered reply for active chat, got %q", messages[0].text)
	}
	if messages[1].text != replyInactive {
		t.Fatalf("expected inactive reply, got %q", messages[1].text)
	}
	if messages[2].text != introHTML(999) {
		t.Fatalf("expected intro reply for unknown chat, got %q", messages[2].text)
	}
}

func TestHandleIgnoresGroupChatsAndNonTextUpdates(t *testing.T) {
	t.Parallel()

	b, sent := newStubBot(t)
	h := newTestHandler()

	h.handle(context.Background(), b, &models.Update{})
	if len(sent()) != 0 {
		t.Fatal("expected no reaction for updates without a message")
	}

	h.handle(context.Background(), b, &models.Update{
		Message: &models.Message{
			Chat: models.Chat{ID: -100, Type: models.ChatTypeGroup},
			Text: "/start",
		},
	})

	messages := sent()
	if len(messages) != 1 {
		t.Fatalf("expected private-only warning in group chat, got %d messages", len(messages))
	}
	if messages[0].text != replyPrivateOnly {
		t.Fatalf("unexpected reply, got %q", messages[0].text)
	}
}

func TestHandleUnsupportedMediaReplies(t *testing.T) {
	t.Parallel()

	b, sent := newStubBot(t)
	h := newTestHandler()

	h.handle(context.Background(), b, &models.Update{
		Message: &models.Message{
			Chat: models.Chat{ID: 12, Type: models.ChatTypePrivate},
			Text: "just words",
		},
	})

	messages := sent()
	if len(messages) != 1 || messages[0].text != replyUnsupported {
		t.Fatalf("unexpected reply for unsupported media: %+v", messages)
	}
}

func TestHandleCallbackIgnoresMalformedUpdates(t *testing.T) {
	t.Parallel()

	b, sent := newStubBot(t)
	h := newTestHandler()

	h.handleCallback(context.Background(), b, &models.Update{})
	if len(sent()) != 0 {
		t.Fatal("expected no reaction for updates without callback query")
	}

	group := models.MaybeInaccessibleMessage{
		Type: models.MaybeInaccessibleMessageTypeMessage,
		Message: &models.Message{
			ID:   5,
			Chat: models.Chat{ID: -100, Type: models.ChatTypeSupergroup},
		},
	}
	h.handleCallback(context.Background(), b, &models.Update{
		CallbackQuery: &models.CallbackQuery{ID: "q1", Message: group},
	})
	if len(sent()) != 0 {
		t.Fatal("expected no reaction for group chats")
	}
}

func TestHandleCallbackUnknownDataAnswersQuery(t *testing.T) {
	t.Parallel()

	b, sent := newJSONStubBot(t)
	h := newTestHandler()

	h.handleCallback(context.Background(), b, &models.Update{
		CallbackQuery: &models.CallbackQuery{
			ID: "q2",
			Message: models.MaybeInaccessibleMessage{
				Type: models.MaybeInaccessibleMessageTypeMessage,
				Message: &models.Message{
					ID:   6,
					Chat: models.Chat{ID: 3, Type: models.ChatTypePrivate},
				},
			},
			Data: "other-prefix",
		},
	})

	callbackCalls := sent()
	if len(callbackCalls) != 1 || callbackCalls[0] != "answerCallbackQuery" {
		t.Fatalf("expected the query to be answered once, got %+v", callbackCalls)
	}
}

func newE2EHandler(t *testing.T) (*tests.TestApp, *mittag.Scraper, *updateHandler) {
	t.Helper()

	app, scraper := newMittagTestScraper(t)

	return app, scraper, &updateHandler{
		logger:  app.Logger(),
		scraper: scraper,
		pending: newPendingMedia(),
		links:   &chatLinks{app: app},
	}
}

func newMittagTestScraper(t *testing.T) (*tests.TestApp, *mittag.Scraper) {
	t.Helper()

	app, err := tests.NewTestApp()
	if err != nil {
		t.Fatalf("failed to create test app: %v", err)
	}
	t.Cleanup(app.Cleanup)
	BindHooks(app)

	app.OnRecordCreate("menus").BindFunc(func(e *core.RecordEvent) error {
		f, ok := e.Record.Get("file").(*filesystem.File)
		if !ok || f == nil {
			return e.Next()
		}
		rc, err := f.Reader.Open()
		if err != nil {
			return e.Next()
		}
		defer rc.Close()
		return e.Next()
	})

	scraper := mittag.NewScraper(app, nil, time.Minute)
	t.Cleanup(scraper.Close)
	return app, scraper
}

func createUploadRestaurantE2E(t *testing.T, app core.App, slug string) *restaurant.Restaurant {
	t.Helper()

	collection, err := app.FindCachedCollectionByNameOrId("restaurants")
	if err != nil {
		t.Fatalf("failed to find restaurants collection: %v", err)
	}

	record := core.NewRecord(collection)
	record.Set("name", "Gasthaus "+slug)
	record.Set("slug", slug)
	record.Set("method", restaurant.MethodUpload)
	record.Set("latitude", 48.5)
	record.Set("longitude", 9.1)
	if err := app.Save(record); err != nil {
		t.Fatalf("failed to save restaurant record: %v", err)
	}
	return restaurant.New(record)
}

func testImageBytes(t *testing.T) []byte {
	t.Helper()

	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("failed to encode test image: %v", err)
	}
	return buf.Bytes()
}

func TestSingleBoundRestaurantStartsUploadDirectly(t *testing.T) {
	t.Parallel()

	app, scraper, h := newE2EHandler(t)
	r := createUploadRestaurantE2E(t, app, "e2e-single")
	bindChat(t, app, 4100, r.ID)

	filePath := filepath.Join(t.TempDir(), "upload.png")
	if err := os.WriteFile(filePath, testImageBytes(t), 0o644); err != nil {
		t.Fatalf("failed to write upload file: %v", err)
	}

	b, sent := newJSONStubBot(t)

	h.handle(context.Background(), b, &models.Update{
		Message: &models.Message{
			Chat: models.Chat{ID: 4100, Type: models.ChatTypePrivate},
			Photo: []models.PhotoSize{
				{FileID: "photo-1", Width: 10, Height: 10},
			},
		},
	})

	messages := sent()
	if len(messages) == 0 {
		t.Fatal("expected a reply")
	}
	if len(messages) == 0 || messages[0] != "getFile" {
		t.Fatalf("expected a getFile call through downloadMedia, got %v", messages)
	}
	_ = scraper
}

func TestMultiBoundRestaurantStoresPendingMedia(t *testing.T) {
	t.Parallel()

	app, _, h := newE2EHandler(t)
	first := createUploadRestaurantE2E(t, app, "e2e-multi-a")
	second := createUploadRestaurantE2E(t, app, "e2e-multi-b")
	bindMulti(t, app, 4200, []string{first.ID, second.ID})

	b, sent := newStubBot(t)

	h.handle(context.Background(), b, &models.Update{
		Message: &models.Message{
			Chat: models.Chat{ID: 4200, Type: models.ChatTypePrivate},
			Photo: []models.PhotoSize{
				{FileID: "photo-multi", Width: 10, Height: 10},
			},
		},
	})

	messages := sent()
	if len(messages) != 1 {
		t.Fatalf("expected the restaurant picker, got %d messages", len(messages))
	}

	kind, fileID, err := h.pending.take(4200)
	if err != nil {
		t.Fatalf("expected pending media to be stored: %v", err)
	}
	if kind != telegramMediaImage || fileID != "photo-multi" {
		t.Fatalf("unexpected pending entry: kind=%q fileID=%q", kind, fileID)
	}
}

func TestHandleCallbackConsumesPendingMedia(t *testing.T) {
	t.Parallel()

	app, _, h := newE2EHandler(t)
	picked := createUploadRestaurantE2E(t, app, "e2e-callback")
	bindMulti(t, app, 4300, []string{picked.ID})
	createUploadRestaurantE2E(t, app, "e2e-callback-b")

	h.pending.store(4300, telegramMediaPDF, "file-pdf")

	b, sent := newJSONStubBot(t)

	h.handleCallback(context.Background(), b, &models.Update{
		CallbackQuery: &models.CallbackQuery{
			ID: "cb-1",
			Message: models.MaybeInaccessibleMessage{
				Type: models.MaybeInaccessibleMessageTypeMessage,
				Message: &models.Message{
					ID:   55,
					Chat: models.Chat{ID: 4300, Type: models.ChatTypePrivate},
				},
			},
			Data: callbackPrefix + picked.ID,
		},
	})

	methods := sent()
	found := false
	for _, m := range methods {
		if m == "editMessageText" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected the picker message to be edited, got %v", methods)
	}

	if _, _, err := h.pending.take(4300); err == nil {
		t.Fatal("expected pending media to be consumed by the callback")
	}
}

func TestHandleCallbackExpiredPendingMedia(t *testing.T) {
	t.Parallel()

	app, _, h := newE2EHandler(t)
	picked := createUploadRestaurantE2E(t, app, "e2e-expired")
	bindMulti(t, app, 4400, []string{picked.ID})
	createUploadRestaurantE2E(t, app, "e2e-expired-b")

	b, sent := newJSONStubBot(t)

	h.handleCallback(context.Background(), b, &models.Update{
		CallbackQuery: &models.CallbackQuery{
			ID: "cb-2",
			Message: models.MaybeInaccessibleMessage{
				Type: models.MaybeInaccessibleMessageTypeMessage,
				Message: &models.Message{
					ID:   66,
					Chat: models.Chat{ID: 4400, Type: models.ChatTypePrivate},
				},
			},
			Data: callbackPrefix + picked.ID,
		},
	})

	methods := sent()
	found := false
	for _, m := range methods {
		if m == "editMessageText" {
			found = true
		}
	}
	if found {
		t.Fatalf("expected no edit for expired pending media, got %v", methods)
	}
}

func telegramStubServer(t *testing.T, fileBytes []byte, filePath string) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case path.Base(r.URL.Path) == "getFile":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"result": map[string]any{
					"file_id":   "stub-file",
					"file_size": len(fileBytes),
					"file_path": filePath,
				},
			})
		case strings.HasPrefix(r.URL.Path, "/file/bot"):
			_, _ = w.Write(fileBytes)
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": true})
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func newStubBotOn(t *testing.T, serverURL string) *bot.Bot {
	t.Helper()

	b, err := bot.New("test-token", bot.WithServerURL(serverURL), bot.WithSkipGetMe())
	if err != nil {
		t.Fatalf("failed to create bot: %v", err)
	}
	return b
}

func newSilentHandler() *updateHandler {
	return &updateHandler{logger: slog.New(slog.DiscardHandler)}
}

func pngMediaBytes(t *testing.T) []byte {
	t.Helper()

	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	var buf syncBuffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("failed to encode png: %v", err)
	}
	return buf.Bytes()
}

type syncBuffer struct {
	mu   sync.Mutex
	data []byte
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.data = append(b.data, p...)
	return len(p), nil
}

func (b *syncBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.data
}

func TestDownloadMediaStoresFile(t *testing.T) {
	t.Parallel()

	blob := pngMediaBytes(t)
	server := telegramStubServer(t, blob, "documents/menu.png")

	b := newStubBotOn(t, server.URL)
	h := newSilentHandler()

	got, err := h.downloadMedia(context.Background(), b, "rest-1", telegramMediaImage, "stub-file")
	if err != nil {
		t.Fatalf("downloadMedia returned error: %v", err)
	}
	defer os.Remove(got)

	if !strings.HasSuffix(got, ".png") {
		t.Fatalf("expected .png suffix from file_path, got %q", got)
	}
	stored, err := os.ReadFile(got)
	if err != nil {
		t.Fatalf("failed to read stored file: %v", err)
	}
	if string(stored) != string(blob) {
		t.Fatal("stored content differs from served bytes")
	}
	if !strings.HasPrefix(got, restaurant.DownloadsFolder) {
		t.Fatalf("expected file inside downloads folder, got %q", got)
	}
}

func TestDownloadMediaFallsBackToKindExtension(t *testing.T) {
	t.Parallel()

	server := telegramStubServer(t, []byte("pdf-bytes"), "documents/menu")

	b := newStubBotOn(t, server.URL)
	h := newSilentHandler()

	got, err := h.downloadMedia(context.Background(), b, "rest-2", telegramMediaPDF, "stub-file")
	if err != nil {
		t.Fatalf("downloadMedia returned error: %v", err)
	}
	defer os.Remove(got)

	if !strings.HasSuffix(got, ".pdf") {
		t.Fatalf("expected .pdf fallback extension, got %q", got)
	}
}

func TestDownloadMediaRejectsOversizedFile(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"result": map[string]any{
				"file_id":   "stub-file",
				"file_size": maxMediaFileSize + 1,
				"file_path": "documents/menu.png",
			},
		})
	}))
	t.Cleanup(server.Close)

	b := newStubBotOn(t, server.URL)
	h := newSilentHandler()

	if _, err := h.downloadMedia(context.Background(), b, "rest-3", telegramMediaImage, "stub-file"); err == nil {
		t.Fatal("expected oversized file rejection, got nil")
	}
}

func TestDownloadMediaPropagatesGetFileError(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"bad file id"}`))
	}))
	t.Cleanup(server.Close)

	b := newStubBotOn(t, server.URL)
	h := newSilentHandler()

	_, err := h.downloadMedia(context.Background(), b, "rest-4", telegramMediaImage, "stub-file")
	if err == nil {
		t.Fatal("expected getFile failure, got nil")
	}
	if !strings.Contains(err.Error(), "get file metadata") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDownloadMediaPropagatesDownloadError(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/file/bot") {
			if hijacker, ok := w.(http.Hijacker); ok {
				conn, _, err := hijacker.Hijack()
				if err == nil {
					_ = conn.Close()
				}
			}
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"result": map[string]any{
				"file_id":   "stub-file",
				"file_size": 10,
				"file_path": "documents/menu.png",
			},
		})
	}))
	t.Cleanup(server.Close)

	b := newStubBotOn(t, server.URL)
	h := newSilentHandler()

	_, err := h.downloadMedia(context.Background(), b, "rest-5", telegramMediaImage, "stub-file")
	if err == nil {
		t.Fatal("expected download failure, got nil")
	}
	if !strings.Contains(err.Error(), "download file") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestHandlePhotoStoresPendingMediaForMultiChat(t *testing.T) {
	t.Parallel()

	blob := pngMediaBytes(t)
	server := telegramStubServer(t, blob, "documents/menu.png")

	app := newTestApp(t)
	BindHooks(app)
	uploadA := createRestaurant(t, app, "handle-upload-a", restaurant.MethodUpload)
	uploadB := createRestaurant(t, app, "handle-upload-b", restaurant.MethodUpload)
	bindMulti(t, app, 5101, []string{uploadA.Id, uploadB.Id})

	h := &updateHandler{
		logger:  app.Logger(),
		pending: newPendingMedia(),
		links:   &chatLinks{app: app},
	}

	b := newStubBotOn(t, server.URL)
	h.handle(context.Background(), b, &models.Update{
		Message: &models.Message{
			Chat: models.Chat{ID: 5101, Type: models.ChatTypePrivate},
			Photo: []models.PhotoSize{
				{FileID: "stub-file", Width: 10, Height: 10},
			},
		},
	})

	kind, fileID, err := h.pending.take(5101)
	if err != nil {
		t.Fatalf("expected pending media for multi chat: %v", err)
	}
	if kind != telegramMediaImage || fileID != "stub-file" {
		t.Fatalf("unexpected pending entry: kind=%q fileID=%q", kind, fileID)
	}
}
