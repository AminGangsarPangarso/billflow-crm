package router

import (
	"context"
	"time"

	"billflow/backend/internal/delivery/http/handler"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/recover"
)

func New(postgresPing, redisPing func(context.Context) error) *fiber.App {
	app := fiber.New(fiber.Config{
		ReadTimeout:           5 * time.Second,
		WriteTimeout:          5 * time.Second,
		IdleTimeout:           30 * time.Second,
		DisableStartupMessage: true,
	})
	app.Use(recover.New())
	app.Get("/health", handler.Health)
	app.Get("/ready", handler.Readiness(postgresPing, redisPing))
	return app
}

func RegisterAuth(app *fiber.App, h *handler.Auth) {
	group := app.Group("/v1/auth")
	group.Post("/login", handler.NoStore, h.Login)
	group.Post("/refresh", handler.NoStore, h.Refresh)
	group.Post("/logout", handler.NoStore, h.Logout)
	group.Get("/me", handler.NoStore, h.RequireAuthentication, h.Me)
}
