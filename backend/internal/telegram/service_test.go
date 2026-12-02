package telegram

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/flohoss/mittagskarte/config"

	_ "github.com/flohoss/mittagskarte/migrations"
	"github.com/go-telegram/bot"
)

func newTelegramConfig(token, secret string, dev bool) *config.Config {
	return &config.Config{
		Dev:              dev,
		TelegramBotToken: token,
		TelegramSecret:   secret,
	}
}

func newBotStubServer(t *testing.T) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestStartDevModePolling(t *testing.T) {
	server := newBotStubServer(t)
	app := newTestApp(t)

	cfg := newTelegramConfig("test-token", "secret", true)
	handler := &updateHandler{
		logger:  app.Logger(),
		pending: newPendingMedia(),
		links:   &chatLinks{app: app},
	}

	b, err := bot.New("test-token", bot.WithServerURL(server.URL), bot.WithSkipGetMe())
	if err != nil {
		t.Fatalf("failed to create stub bot: %v", err)
	}

	svc := &Service{
		cfg:     cfg,
		logger:  slog.New(slog.DiscardHandler),
		bot:     b,
		handler: handler,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := svc.Start(ctx); err != nil {
		t.Fatalf("Start returned error: %v", err)
	}
}

func TestRegisterWebhookRouteDevModeNoop(t *testing.T) {
	app := newTestApp(t)

	cfg := newTelegramConfig("test-token", "secret", true)
	handler := &updateHandler{
		logger:  app.Logger(),
		pending: newPendingMedia(),
		links:   &chatLinks{app: app},
	}

	b, err := bot.New("test-token", bot.WithServerURL(newBotStubServer(t).URL), bot.WithSkipGetMe())
	if err != nil {
		t.Fatalf("failed to create stub bot: %v", err)
	}

	svc := &Service{cfg: cfg, logger: slog.New(slog.DiscardHandler), bot: b, handler: handler}

	if err := svc.RegisterWebhookRoute(nil); err != nil {
		t.Fatalf("RegisterWebhookRoute in dev mode returned error: %v", err)
	}
}

func TestNewBuildsServiceWithStubBot(t *testing.T) {
	server := newBotStubServer(t)
	app := newTestApp(t)

	original := newBot
	t.Cleanup(func() { newBot = original })
	newBot = func(cfg *config.Config, handler *updateHandler) (*bot.Bot, error) {
		return bot.New("test-token", bot.WithServerURL(server.URL), bot.WithSkipGetMe())
	}

	svc, err := New(app, newTelegramConfig("test-token", "secret", true), nil)
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}
	if svc == nil || svc.bot == nil || svc.handler == nil {
		t.Fatal("expected a fully initialised service")
	}
	if svc.handler.links == nil || svc.handler.pending == nil {
		t.Fatal("expected handler links and pending store to be wired")
	}
	if svc.handler.logger == nil {
		t.Fatal("expected handler logger to be wired")
	}
}

func TestNewPropagatesBotCreationError(t *testing.T) {
	app := newTestApp(t)

	original := newBot
	t.Cleanup(func() { newBot = original })
	newBot = func(cfg *config.Config, handler *updateHandler) (*bot.Bot, error) {
		return nil, context.DeadlineExceeded
	}

	if _, err := New(app, newTelegramConfig("test-token", "secret", true), nil); err == nil {
		t.Fatal("expected New to fail, got nil")
	}
}
