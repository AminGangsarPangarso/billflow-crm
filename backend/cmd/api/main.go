package main

import (
	"context"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"billflow/backend/internal/config"
	"billflow/backend/internal/delivery/http/handler"
	"billflow/backend/internal/delivery/http/router"
	"billflow/backend/internal/infrastructure/cache"
	"billflow/backend/internal/infrastructure/database"
	"billflow/backend/internal/infrastructure/security"
	"billflow/backend/internal/usecase/auth"
	"billflow/backend/internal/usecase/crm"

	"github.com/gofiber/fiber/v2"
	"github.com/rs/zerolog"
)

func main() {
	logger := zerolog.New(os.Stderr).With().Timestamp().Logger()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, logger); err != nil {
		logger.Error().Err(err).Msg("API stopped")
		os.Exit(1)
	}
}

func run(ctx context.Context, logger zerolog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	authConfig, err := config.LoadAuth()
	if err != nil {
		return err
	}

	db, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()

	redis, err := cache.Open(cfg.RedisURL)
	if err != nil {
		return err
	}
	defer redis.Close()

	authStore := cache.NewAuthStore(redis)
	tokenSigner := security.NewJWT(authConfig.SigningKey, authConfig.Issuer, authConfig.AccessTTL)
	authService, err := auth.New(database.NewUsers(db), security.Argon2id{}, tokenSigner, authStore, authConfig.RefreshTTL)
	if err != nil {
		return err
	}

	app := router.New(db.Ping, func(ctx context.Context) error {
		return redis.Ping(ctx).Err()
	})
	authHandler := handler.NewAuth(authService, authStore)
	router.RegisterAuth(app, authHandler)
	router.RegisterCRM(app, authHandler, handler.NewCRM(crm.New(database.NewCRM(db))))
	router.RegisterProducts(app, authHandler, handler.NewProducts(crm.NewProducts(database.NewCRM(db))))

	logger.Info().Str("port", cfg.Port).Msg("BillFlow API starting")
	serverErr := make(chan error, 1)
	started := make(chan struct{})
	app.Hooks().OnListen(func(_ fiber.ListenData) error {
		close(started)
		return nil
	})
	go func() {
		serverErr <- app.Listen(net.JoinHostPort("", cfg.Port))
	}()

	select {
	case err := <-serverErr:
		return err
	case <-ctx.Done():
		select {
		case err := <-serverErr:
			return err
		case <-started:
		}
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return app.ShutdownWithContext(shutdownCtx)
	}
}
