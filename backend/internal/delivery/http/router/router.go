package router

import (
	"context"
	"time"

	"billflow/backend/internal/delivery/http/handler"
	"billflow/backend/internal/domain"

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

func RegisterCRM(app *fiber.App, auth *handler.Auth, h *handler.CRM) {
	readWrite := handler.RequireRole(domain.RoleAdmin, domain.RoleStaff)
	adminOnly := handler.RequireRole(domain.RoleAdmin)
	protect := auth.RequireAuthentication

	companies := app.Group("/v1/companies")
	companies.Post("/", protect, readWrite, h.CreateCompany)
	companies.Get("/", protect, readWrite, h.ListCompanies)
	companies.Get("/:id", protect, readWrite, h.GetCompany)
	companies.Patch("/:id", protect, readWrite, h.UpdateCompany)
	companies.Delete("/:id", protect, adminOnly, h.DeleteCompany)

	customers := app.Group("/v1/customers")
	customers.Post("/", protect, readWrite, h.CreateCustomer)
	customers.Get("/", protect, readWrite, h.ListCustomers)
	customers.Get("/:id", protect, readWrite, h.GetCustomer)
	customers.Patch("/:id", protect, readWrite, h.UpdateCustomer)
	customers.Delete("/:id", protect, adminOnly, h.DeleteCustomer)
}
