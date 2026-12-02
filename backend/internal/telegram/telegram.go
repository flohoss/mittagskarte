package telegram

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/flohoss/mittagskarte/config"
	"github.com/flohoss/mittagskarte/internal/mittag"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"ganigeorgiev.com/pocketbase/pocketbase/apis"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

type Service struct {
	cfg     *config.Config
	logger  *slog.Logger
	bot     *bot.Bot
	handler *updateHandler
}

func New(app core.App, cfg *config.Config, scraper *mittag.Scraper) (*Service, error) {
	handler := &updateHandler{
		logger:  app.Logger().WithGroup("telegram"),
		scraper: scraper,
		links:   &chatLinks{app: app},
		pending: newPendingMedia(),
	}

	b, err := newBot(cfg, handler)
	if err != nil {
		return nil, fmt.Errorf("create telegram bot: %w", err)
	}

	return &Service{
		cfg:     cfg,
		logger:  app.Logger().WithGroup("telegram"),
		bot:     b,
		handler: handler,
	}, nil
}

// newBot builds the bot client; it exists as a variable so tests can point it
// at a stub server (the library has no server-url config option in New).
var newBot = func(cfg *config.Config, handler *updateHandler) (*bot.Bot, error) {
	return bot.New(cfg.TelegramBotToken,
		bot.WithDefaultHandler(handler.handle),
		bot.WithCallbackQueryDataHandler(callbackPrefix, bot.MatchTypePrefix, handler.handleCallback),
		bot.WithWebhookSecretToken(cfg.TelegramSecret),
		bot.WithAllowedUpdates(bot.AllowedUpdates{models.AllowedUpdateMessage, models.AllowedUpdateCallbackQuery}),
	)
}

func (s *Service) Start(ctx context.Context) error {
	if s.cfg.Dev {
		deleted, err := s.bot.DeleteWebhook(ctx, &bot.DeleteWebhookParams{
			DropPendingUpdates: true,
		})
		if err != nil {
			return fmt.Errorf("delete telegram webhook for polling: %w", err)
		}
		if !deleted {
			return fmt.Errorf("delete telegram webhook for polling: telegram returned false")
		}
		s.logger.Info("Telegram bot started (long polling)")
		go s.bot.Start(ctx)
		return nil
	}

	s.logger.Info("Telegram bot started (webhook)", "url", s.cfg.TelegramWebhookURL())
	go s.bot.StartWebhook(ctx)
	return nil
}

func (s *Service) RegisterWebhookRoute(se *core.ServeEvent) error {
	if s.cfg.Dev {
		return nil
	}

	se.Router.POST(
		config.TelegramWebhookPathPrefix+s.cfg.TelegramSecret,
		func(re *core.RequestEvent) error {
			s.bot.WebhookHandler().ServeHTTP(re.Response, re.Request)
			return nil
		},
	).Bind(apis.SkipSuccessActivityLog())

	if _, err := s.bot.SetWebhook(context.Background(), &bot.SetWebhookParams{
		URL:                s.cfg.TelegramWebhookURL(),
		SecretToken:        s.cfg.TelegramSecret,
		DropPendingUpdates: true,
	}); err != nil {
		return fmt.Errorf("register telegram webhook: %w", err)
	}

	return nil
}
