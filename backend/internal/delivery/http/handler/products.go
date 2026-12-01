package handler

import (
	"encoding/json"

	"billflow/backend/internal/usecase/crm"

	"github.com/gofiber/fiber/v2"
)

type Products struct{ service *crm.Products }

func NewProducts(service *crm.Products) *Products { return &Products{service: service} }

func (h *Products) Create(c *fiber.Ctx) error {
	return createRecord(c, decodeProduct, h.service.Create)
}

func (h *Products) List(c *fiber.Ctx) error {
	page, limit, valid := pageQuery(c)
	if !valid {
		return crmError(c, crm.ErrInvalid)
	}

	args := c.Context().QueryArgs()
	counts := make(map[string]int, 4)
	args.VisitAll(func(key, _ []byte) { counts[string(key)]++ })
	for key, count := range counts {
		if count != 1 || (key != "page" && key != "limit" && key != "search" && key != "type") {
			return crmError(c, crm.ErrInvalid)
		}
	}

	filter := crm.ProductFilter{Search: c.Query("search")}
	if args.Has("type") {
		kind := c.Query("type")
		filter.Type = &kind
	}

	ctx, cancel := crmContext(c)
	defer cancel()
	records, err := h.service.List(ctx, filter, page, limit)
	return crmResponse(c, fiber.StatusOK, records, err)
}

func (h *Products) Get(c *fiber.Ctx) error {
	return getRecord(c, h.service.Get)
}

func (h *Products) Update(c *fiber.Ctx) error {
	return updateRecord(c, decodeProduct, h.service.Update)
}

func (h *Products) Delete(c *fiber.Ctx) error {
	return deleteRecord(c, h.service.Delete)
}

func decodeProduct(c *fiber.Ctx) (crm.ProductInput, bool) {
	var input crm.ProductInput
	ok := readCRMBody(c, map[string]func(*json.Decoder) bool{
		"name": decodeField(&input.Name), "description": decodeField(&input.Description),
		"price": decodeField(&input.Price), "type": decodeField(&input.Type),
	})
	return input, ok
}
