package router

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"billflow/backend/internal/delivery/http/handler"
	"billflow/backend/internal/domain"
	"billflow/backend/internal/infrastructure/security"
	"billflow/backend/internal/usecase/auth"
	"billflow/backend/internal/usecase/crm"
)

type productRepo struct{}

func (productRepo) CreateProduct(_ context.Context, input crm.ProductInput) (domain.Product, error) {
	return domain.Product{ID: 1, Name: *input.Name.Value, Description: input.Description.Value,
		Price: *input.Price.Value, Type: *input.Type.Value}, nil
}
func (productRepo) ListProducts(_ context.Context, filter crm.ProductFilter, limit, offset int64) ([]domain.Product, int64, error) {
	if filter.Search != "" && (filter.Search != "book" || filter.Type == nil || *filter.Type != "service" || limit != 2 || offset != 2) {
		return nil, 0, errors.New("unexpected repository arguments")
	}
	return []domain.Product{{ID: 1}}, 3, nil
}
func (productRepo) GetProduct(_ context.Context, id int64) (domain.Product, error) {
	switch id {
	case 1:
		return domain.Product{ID: id}, nil
	case 9:
		return domain.Product{}, errors.New("private database error")
	default:
		return domain.Product{}, crm.ErrNotFound
	}
}
func (productRepo) UpdateProduct(_ context.Context, id int64, input crm.ProductInput) (domain.Product, error) {
	if id != 1 {
		return domain.Product{}, crm.ErrNotFound
	}
	if !input.Description.Set || input.Description.Value != nil || input.Name.Set || input.Price.Set || input.Type.Set {
		return domain.Product{}, errors.New("unexpected patch")
	}
	return domain.Product{ID: id, Name: "Book", Price: 2000, Type: "product"}, nil
}
func (productRepo) DeleteProduct(_ context.Context, id int64) error {
	switch id {
	case 1:
		return nil
	case 2:
		return crm.ErrConflict
	default:
		return crm.ErrNotFound
	}
}

func TestProductRoutes(t *testing.T) {
	users := &testUsers{user: domain.User{ID: 1, Role: domain.RoleStaff}}
	signer := security.NewJWT(bytes.Repeat([]byte{8}, 32), "product-test", time.Minute)
	authService, err := auth.New(users, security.Argon2id{}, signer, nil, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	access, _, err := signer.Issue(1)
	if err != nil {
		t.Fatal(err)
	}
	app := New(nil, nil)
	RegisterProducts(app, handler.NewAuth(authService, nil), handler.NewProducts(crm.NewProducts(productRepo{})))
	const base = "/v1/products"
	send := func(method, path, body, token string, status int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, base+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != status {
			t.Fatalf("%s %s: got status %d, expected %d (body read error: %v)", method, path, res.StatusCode, status, err)
		}
		return data
	}
	for _, route := range []struct{ method, path string }{
		{"POST", ""}, {"GET", ""}, {"GET", "/1"}, {"PATCH", "/1"}, {"DELETE", "/1"},
	} {
		send(route.method, route.path, "", "", 401)
	}
	send("GET", "", "", "invalid", 401)
	send("DELETE", "/1", "", access, 403)
	payload := send("POST", "", `{"name":" Book ","description":" Useful ","price":9223372036854775807,"type":"product"}`, access, 201)
	var product domain.Product
	if err := json.Unmarshal(payload, &product); err != nil || product.Name != "Book" ||
		product.Description == nil || *product.Description != "Useful" || product.Price != 9223372036854775807 {
		t.Fatal("unexpected create payload")
	}
	for _, price := range []string{"-1", "1.1", "1e3", "9223372036854775808", `"100"`, "null", "true"} {
		send("POST", "", `{"name":"Book","type":"product","price":`+price+`}`, access, 400)
		send("PATCH", "/1", `{"price":`+price+`}`, access, 400)
	}
	for _, invalid := range []string{`{}`, `{"name":" "}`, `{"type":"other"}`, `{"type":null}`, `{"name":null}`, `{"bogus":1}`, `{"price":0,"price":1}`} {
		send("PATCH", "/1", invalid, access, 400)
	}
	send("POST", "", `{"name":"Book","price":0}`, access, 400)
	send("POST", "", `{"name":"Book","price":0,"type":"PRODUCT"}`, access, 400)
	for _, query := range []string{"page=0", "limit=101", "page=bad", "type=other", "type=", "type=product&type=service", "search=a&search=b", "sort=name"} {
		send("GET", "?"+query, "", access, 400)
	}
	for _, tt := range []struct {
		query       string
		page, limit int64
	}{
		{"", 1, 10}, {"?search=%20book%20&type=service&page=2&limit=2", 2, 2},
	} {
		var result crm.Page[domain.Product]
		if err := json.Unmarshal(send("GET", tt.query, "", access, 200), &result); err != nil ||
			len(result.Data) != 1 || result.Pagination != (crm.Pagination{Page: tt.page, Limit: tt.limit, Total: 3}) {
			t.Fatal("unexpected product pagination")
		}
	}
	send("GET", "/1", "", access, 200)
	send("GET", "/2", "", access, 404)
	send("GET", "/0", "", access, 400)
	if string(send("GET", "/9", "", access, 500)) != `{"error":"internal server error"}` {
		t.Fatal("unexpected public server error")
	}
	payload = send("PATCH", "/1", `{"description":null}`, access, 200)
	if err := json.Unmarshal(payload, &product); err != nil || product.Description != nil || product.Price != 2000 {
		t.Fatal("unexpected patch payload")
	}
	send("PATCH", "/2", `{"description":null}`, access, 404)
	users.user.Role = domain.RoleAdmin
	if len(send("DELETE", "/1", "", access, 204)) != 0 {
		t.Fatal("204 returned a body")
	}
	send("DELETE", "/2", "", access, 409)
	send("DELETE", "/3", "", access, 404)
}
