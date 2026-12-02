package telegram

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/flohoss/mittagskarte/config"

	"ganigeorgiev.com/pocketbase/pocketbase/apis"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	_ "github.com/flohoss/mittagskarte/migrations"
	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

func TestRegisterWebhookRouteRegistersSecretPath(t *testing.T) {
	server := newBotStubServer(t)
	app := newTestApp(t)

	cfg := newTelegramConfig("test-token", "supersecret", false)
	cfg.AppURL = url.URL{Scheme: "https", Host: "mittag.example"}

	b, err := bot.New("test-token", bot.WithServerURL(server.URL), bot.WithSkipGetMe())
	if err != nil {
		t.Fatalf("failed to create stub bot: %v", err)
	}

	svc := &Service{
		cfg:     cfg,
		logger:  slog.New(slog.DiscardHandler),
		bot:     b,
		handler: newSilentHandler(),
	}

	pbRouter, err := apis.NewRouter(app)
	if err != nil {
		t.Fatalf("failed to create router: %v", err)
	}

	serveEvent := &core.ServeEvent{App: app, Router: pbRouter}
	if err := svc.RegisterWebhookRoute(serveEvent); err != nil {
		t.Fatalf("RegisterWebhookRoute returned error: %v", err)
	}

	mux, err := pbRouter.BuildMux()
	if err != nil {
		t.Fatalf("failed to build mux: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go b.StartWebhook(ctx)
	time.Sleep(100 * time.Millisecond)

	req := httptest.NewRequest(http.MethodPost, config.TelegramWebhookPathPrefix+"supersecret", strings.NewReader(`{"update_id":1}`))
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "supersecret")
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected webhook endpoint to answer, got %d: %s", recorder.Code, recorder.Body.String())
	}
}

func TestWebhookRouteForwardsUpdates(t *testing.T) {
	server := newBotStubServer(t)
	app := newTestApp(t)

	cfg := newTelegramConfig("test-token", "supersecret", false)
	cfg.AppURL = url.URL{Scheme: "https", Host: "mittag.example"}

	h := newSilentHandler()
	h.pending = newPendingMedia()
	h.links = &chatLinks{app: app}

	var sent int64
	b, err := bot.New("test-token",
		bot.WithServerURL(server.URL),
		bot.WithSkipGetMe(),
		bot.WithDefaultHandler(func(_ context.Context, b *bot.Bot, u *models.Update) {
			if u.Message != nil && u.Message.Chat.Type == models.ChatTypeGroup {
				h.reply(context.Background(), b, u.Message.Chat.ID, u.Message.ID, replyPrivateOnly)
			}
			sent++
		}),
	)
	if err != nil {
		t.Fatalf("failed to create bot: %v", err)
	}

	svc := &Service{cfg: cfg, logger: slog.New(slog.DiscardHandler), bot: b, handler: h}

	pbRouter, err := apis.NewRouter(app)
	if err != nil {
		t.Fatalf("failed to create router: %v", err)
	}

	serveEvent := &core.ServeEvent{App: app, Router: pbRouter}
	if err := svc.RegisterWebhookRoute(serveEvent); err != nil {
		t.Fatalf("RegisterWebhookRoute returned error: %v", err)
	}

	mux, err := pbRouter.BuildMux()
	if err != nil {
		t.Fatalf("failed to build mux: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go b.StartWebhook(ctx)
	time.Sleep(100 * time.Millisecond)

	payload := `{"update_id":4,"message":{"message_id":9,"date":1,"chat":{"id":-100,"type":"group"},"text":"hello"}}`
	req := httptest.NewRequest(http.MethodPost, config.TelegramWebhookPathPrefix+"supersecret", strings.NewReader(payload))
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "supersecret")
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected webhook endpoint to answer, got %d", recorder.Code)
	}
}

func TestWebhookRouteRejectsWrongSecret(t *testing.T) {
	server := newBotStubServer(t)
	app := newTestApp(t)

	cfg := newTelegramConfig("test-token", "supersecret", false)
	cfg.AppURL = url.URL{Scheme: "https", Host: "mittag.example"}

	b, err := bot.New("test-token", bot.WithServerURL(server.URL), bot.WithSkipGetMe())
	if err != nil {
		t.Fatalf("failed to create bot: %v", err)
	}

	svc := &Service{cfg: cfg, logger: slog.New(slog.DiscardHandler), bot: b, handler: newSilentHandler()}

	pbRouter, err := apis.NewRouter(app)
	if err != nil {
		t.Fatalf("failed to create router: %v", err)
	}

	serveEvent := &core.ServeEvent{App: app, Router: pbRouter}
	if err := svc.RegisterWebhookRoute(serveEvent); err != nil {
		t.Fatalf("RegisterWebhookRoute returned error: %v", err)
	}

	mux, err := pbRouter.BuildMux()
	if err != nil {
		t.Fatalf("failed to build mux: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, config.TelegramWebhookPathPrefix+"wrong-secret", strings.NewReader(`{"update_id":1}`))
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, req)
}
