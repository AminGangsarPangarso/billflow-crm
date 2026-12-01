package router

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

type crmRepo struct{}

func (crmRepo) CreateCompany(context.Context, crm.CompanyInput) (domain.Company, error) {
	return domain.Company{ID: 1}, nil
}
func (crmRepo) ListCompanies(context.Context, int64, int64) ([]domain.Company, int64, error) {
	return []domain.Company{{ID: 1}}, 1, nil
}
func (crmRepo) GetCompany(_ context.Context, id int64) (domain.Company, error) {
	if id == 2 {
		return domain.Company{}, crm.ErrNotFound
	}
	if id == 3 {
		return domain.Company{}, errors.New("private database error")
	}
	return domain.Company{ID: id}, nil
}
func (crmRepo) UpdateCompany(_ context.Context, id int64, _ crm.CompanyInput) (domain.Company, error) {
	return domain.Company{ID: id}, nil
}
func (crmRepo) DeleteCompany(_ context.Context, id int64) error {
	if id == 2 {
		return crm.ErrConflict
	}
	return nil
}
func (crmRepo) CreateCustomer(_ context.Context, in crm.CustomerInput) (domain.Customer, error) {
	if *in.CompanyID.Value == 2 {
		return domain.Customer{}, crm.ErrCompanyNotFound
	}
	return domain.Customer{ID: 1, CompanyID: *in.CompanyID.Value}, nil
}
func (crmRepo) ListCustomers(_ context.Context, filter crm.CustomerFilter, limit, offset int64) ([]domain.Customer, int64, error) {
	if filter.CompanyID != nil && (*filter.CompanyID != 1 || filter.Search != "name" || limit != 5 || offset != 10) {
		return nil, 0, errors.New("unexpected customer filters")
	}
	return nil, 9, nil
}
func (crmRepo) GetCustomer(_ context.Context, id int64) (domain.Customer, error) {
	return domain.Customer{ID: id}, nil
}
func (crmRepo) UpdateCustomer(_ context.Context, id int64, _ crm.CustomerInput) (domain.Customer, error) {
	return domain.Customer{ID: id}, nil
}
func (crmRepo) DeleteCustomer(_ context.Context, id int64) error {
	if id == 2 {
		return crm.ErrConflict
	}
	return nil
}

func TestCRMRoutes(t *testing.T) {
	users := &testUsers{user: domain.User{ID: 1, Role: domain.RoleStaff}}
	signer := security.NewJWT(bytes.Repeat([]byte{7}, 32), "crm-tests", time.Minute)
	authService, err := auth.New(users, security.Argon2id{}, signer, nil, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := signer.Issue(1)
	if err != nil {
		t.Fatal(err)
	}
	app := New(nil, nil)
	RegisterCRM(app, handler.NewAuth(authService, nil), handler.NewCRM(crm.New(crmRepo{})))

	request := func(t *testing.T, method, path, body, bearer string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		response, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		payload, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != want {
			t.Fatalf("%s %s: got %d, want %d", method, path, response.StatusCode, want)
		}
		if want == 204 && len(payload) != 0 {
			t.Fatal("204 has a response body")
		}
		return payload
	}

	for _, resource := range []string{"companies", "customers"} {
		base := "/v1/" + resource
		for _, route := range []struct{ method, path string }{
			{"POST", base}, {"GET", base}, {"GET", base + "/1"},
			{"PATCH", base + "/1"}, {"DELETE", base + "/1"},
		} {
			request(t, route.method, route.path, "", "", 401)
		}
		request(t, "GET", base, "", "malformed", 401)
		request(t, "DELETE", base+"/1", "", token, 403)
		request(t, "GET", base+"/1", "", token, 200)
		request(t, "PATCH", base+"/1", `{"phone":null}`, token, 200)
		request(t, "PATCH", base+"/1", `{}`, token, 400)
		request(t, "GET", base+"/0", "", token, 400)
		for _, params := range []string{"page=-1", "limit=101", "page=", "limit=abc", "page=1&page=2", "page=9223372036854775807"} {
			request(t, "GET", base+"?"+params, "", token, 400)
		}
	}

	request(t, "POST", "/v1/companies", `{"name":"Studio"}`, token, 201)
	request(t, "POST", "/v1/customers", `{"name":"Name","company_id":1}`, token, 201)
	request(t, "POST", "/v1/customers", `{"name":"Name","company_id":2}`, token, 400)
	request(t, "POST", "/v1/customers", `{"name":"Name","company_id":"1"}`, token, 400)
	for _, body := range []string{`{"name": " "}`, `{"name":"A","name":"B"}`, `{"name":"A","role":"admin"}`, `{"name":"A"}{}`} {
		request(t, "POST", "/v1/companies", body, token, 400)
	}
	request(t, "GET", "/v1/customers?company_id=-1", "", token, 400)
	request(t, "GET", "/v1/companies/2", "", token, 404)
	failure := request(t, "GET", "/v1/companies/3", "", token, 500)
	if string(failure) != `{"error":"internal server error"}` {
		t.Fatal("unexpected public failure message")
	}

	for _, test := range []struct {
		path                     string
		page, limit, total, rows int64
	}{
		{"/v1/companies", 1, 10, 1, 1},
		{"/v1/customers?company_id=1&search=%20name%20&page=3&limit=5", 3, 5, 9, 0},
	} {
		body := request(t, "GET", test.path, "", token, 200)
		var page crm.Page[json.RawMessage]
		if err := json.Unmarshal(body, &page); err != nil || page.Data == nil || int64(len(page.Data)) != test.rows ||
			page.Pagination != (crm.Pagination{Page: test.page, Limit: test.limit, Total: test.total}) {
			t.Fatal(fmt.Errorf("unexpected pagination response for %s", test.path))
		}
	}

	users.user.Role = domain.RoleAdmin
	for _, resource := range []string{"companies", "customers"} {
		request(t, "DELETE", "/v1/"+resource+"/1", "", token, 204)
		request(t, "DELETE", "/v1/"+resource+"/2", "", token, 409)
	}
}
