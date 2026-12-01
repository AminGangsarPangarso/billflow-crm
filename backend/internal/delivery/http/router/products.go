package router

import (
	"billflow/backend/internal/delivery/http/handler"
	"billflow/backend/internal/domain"

	"github.com/gofiber/fiber/v2"
)

func RegisterProducts(app *fiber.App, auth *handler.Auth, h *handler.Products) {
	group := app.Group("/v1/products")
	readWrite := handler.RequireRole(domain.RoleAdmin, domain.RoleStaff)
	protect := auth.RequireAuthentication

	group.Post("/", protect, readWrite, h.Create)
	group.Get("/", protect, readWrite, h.List)
	group.Get("/:id", protect, readWrite, h.Get)
	group.Patch("/:id", protect, readWrite, h.Update)
	group.Delete("/:id", protect, handler.RequireRole(domain.RoleAdmin), h.Delete)
}
