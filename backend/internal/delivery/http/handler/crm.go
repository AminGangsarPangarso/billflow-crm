package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"billflow/backend/internal/usecase/crm"

	"github.com/gofiber/fiber/v2"
)

type CRM struct{ service *crm.Service }

func NewCRM(service *crm.Service) *CRM { return &CRM{service: service} }

func (h *CRM) CreateCompany(c *fiber.Ctx) error {
	return createRecord(c, decodeCompany, h.service.CreateCompany)
}

func (h *CRM) GetCompany(c *fiber.Ctx) error {
	return getRecord(c, h.service.GetCompany)
}

func (h *CRM) UpdateCompany(c *fiber.Ctx) error {
	return updateRecord(c, decodeCompany, h.service.UpdateCompany)
}

func (h *CRM) DeleteCompany(c *fiber.Ctx) error {
	return deleteRecord(c, h.service.DeleteCompany)
}

func (h *CRM) ListCompanies(c *fiber.Ctx) error {
	page, limit, valid := pageQuery(c)
	if !valid {
		return crmError(c, crm.ErrInvalid)
	}
	ctx, cancel := crmContext(c)
	defer cancel()
	rows, err := h.service.ListCompanies(ctx, page, limit)
	return crmResponse(c, fiber.StatusOK, rows, err)
}

func (h *CRM) CreateCustomer(c *fiber.Ctx) error {
	return createRecord(c, decodeCustomer, h.service.CreateCustomer)
}

func (h *CRM) GetCustomer(c *fiber.Ctx) error {
	return getRecord(c, h.service.GetCustomer)
}

func (h *CRM) UpdateCustomer(c *fiber.Ctx) error {
	return updateRecord(c, decodeCustomer, h.service.UpdateCustomer)
}

func (h *CRM) DeleteCustomer(c *fiber.Ctx) error {
	return deleteRecord(c, h.service.DeleteCustomer)
}

func (h *CRM) ListCustomers(c *fiber.Ctx) error {
	page, limit, valid := pageQuery(c)
	if !valid {
		return crmError(c, crm.ErrInvalid)
	}
	args := c.Context().QueryArgs()
	filter := crm.CustomerFilter{Search: c.Query("search")}
	if len(args.PeekMulti("search")) > 1 {
		return crmError(c, crm.ErrInvalid)
	}
	if args.Has("company_id") {
		id, ok := positiveInt(c.Query("company_id"))
		if !ok || len(args.PeekMulti("company_id")) != 1 {
			return crmError(c, crm.ErrInvalid)
		}
		filter.CompanyID = &id
	}
	ctx, cancel := crmContext(c)
	defer cancel()
	rows, err := h.service.ListCustomers(ctx, filter, page, limit)
	return crmResponse(c, fiber.StatusOK, rows, err)
}

func createRecord[I, T any](c *fiber.Ctx, decode func(*fiber.Ctx) (I, bool), create func(context.Context, I) (T, error)) error {
	input, ok := decode(c)
	if !ok {
		return crmError(c, crm.ErrInvalid)
	}
	ctx, cancel := crmContext(c)
	defer cancel()
	record, err := create(ctx, input)
	return crmResponse(c, fiber.StatusCreated, record, err)
}

func getRecord[T any](c *fiber.Ctx, get func(context.Context, int64) (T, error)) error {
	id, ok := positiveInt(c.Params("id"))
	if !ok {
		return crmError(c, crm.ErrInvalid)
	}
	ctx, cancel := crmContext(c)
	defer cancel()
	record, err := get(ctx, id)
	return crmResponse(c, fiber.StatusOK, record, err)
}

func updateRecord[I, T any](c *fiber.Ctx, decode func(*fiber.Ctx) (I, bool), update func(context.Context, int64, I) (T, error)) error {
	id, ok := positiveInt(c.Params("id"))
	if !ok {
		return crmError(c, crm.ErrInvalid)
	}
	input, ok := decode(c)
	if !ok {
		return crmError(c, crm.ErrInvalid)
	}
	ctx, cancel := crmContext(c)
	defer cancel()
	record, err := update(ctx, id, input)
	return crmResponse(c, fiber.StatusOK, record, err)
}

func deleteRecord(c *fiber.Ctx, remove func(context.Context, int64) error) error {
	id, ok := positiveInt(c.Params("id"))
	if !ok {
		return crmError(c, crm.ErrInvalid)
	}
	ctx, cancel := crmContext(c)
	defer cancel()
	if err := remove(ctx, id); err != nil {
		return crmError(c, err)
	}
	return c.Status(fiber.StatusNoContent).Send(nil)
}

func crmContext(c *fiber.Ctx) (context.Context, context.CancelFunc) {
	return context.WithTimeout(c.UserContext(), 4*time.Second)
}

func crmResponse(c *fiber.Ctx, status int, record any, err error) error {
	if err != nil {
		return crmError(c, err)
	}
	return c.Status(status).JSON(record)
}

func crmError(c *fiber.Ctx, err error) error {
	status, message := fiber.StatusInternalServerError, "internal server error"
	switch {
	case errors.Is(err, crm.ErrInvalid):
		status, message = fiber.StatusBadRequest, strings.TrimPrefix(err.Error(), "invalid request: ")
	case errors.Is(err, crm.ErrCompanyNotFound):
		status, message = fiber.StatusBadRequest, crm.ErrCompanyNotFound.Error()
	case errors.Is(err, crm.ErrNotFound):
		status, message = fiber.StatusNotFound, crm.ErrNotFound.Error()
	case errors.Is(err, crm.ErrConflict):
		status, message = fiber.StatusConflict, crm.ErrConflict.Error()
	}
	return c.Status(status).JSON(fiber.Map{"error": message})
}

func positiveInt(raw string) (int64, bool) {
	value, err := strconv.ParseUint(raw, 10, 63)
	return int64(value), err == nil && value > 0
}

func pageQuery(c *fiber.Ctx) (int64, int64, bool) {
	read := func(key string, fallback int64) (int64, bool) {
		values := c.Context().QueryArgs().PeekMulti(key)
		switch len(values) {
		case 0:
			return fallback, true
		case 1:
			return positiveInt(string(values[0]))
		default:
			return 0, false
		}
	}
	page, pageOK := read("page", 1)
	limit, limitOK := read("limit", 10)
	return page, limit, pageOK && limitOK
}

func decodeCompany(c *fiber.Ctx) (crm.CompanyInput, bool) {
	var in crm.CompanyInput
	fields := contactFields(&in.ContactInput)
	fields["logo_url"] = decodeField(&in.LogoURL)
	ok := readCRMBody(c, fields)
	return in, ok
}

func decodeCustomer(c *fiber.Ctx) (crm.CustomerInput, bool) {
	var in crm.CustomerInput
	fields := contactFields(&in.ContactInput)
	fields["company_id"] = decodeField(&in.CompanyID)
	ok := readCRMBody(c, fields)
	return in, ok
}

func contactFields(in *crm.ContactInput) map[string]func(*json.Decoder) bool {
	return map[string]func(*json.Decoder) bool{
		"name": decodeField(&in.Name), "email": decodeField(&in.Email),
		"phone": decodeField(&in.Phone), "address": decodeField(&in.Address),
	}
}

func decodeField[T any](field *crm.Field[T]) func(*json.Decoder) bool {
	return func(decoder *json.Decoder) bool {
		if field.Set {
			return false
		}
		field.Set = true
		return decoder.Decode(&field.Value) == nil
	}
}

func readCRMBody(c *fiber.Ctx, fields map[string]func(*json.Decoder) bool) bool {
	mediaType, _, err := mime.ParseMediaType(c.Get(fiber.HeaderContentType))
	body := c.BodyRaw()
	if err != nil || mediaType != "application/json" || c.Get(fiber.HeaderContentEncoding) != "" ||
		len(body) > 64*1024 || !utf8.Valid(body) {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	opening, err := decoder.Token()
	if err != nil || opening != json.Delim('{') {
		return false
	}
	for decoder.More() {
		key, err := decoder.Token()
		name, ok := key.(string)
		decode := fields[name]
		if err != nil || !ok || decode == nil || !decode(decoder) {
			return false
		}
	}
	closing, err := decoder.Token()
	if err != nil || closing != json.Delim('}') {
		return false
	}
	_, err = decoder.Token()
	return err == io.EOF
}
