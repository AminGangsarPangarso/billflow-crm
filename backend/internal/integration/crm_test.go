package integration

import (
	"context"
	"errors"
	"net/url"
	"os"
	"testing"
	"time"

	"billflow/backend/internal/infrastructure/database"
	"billflow/backend/internal/usecase/crm"
)

func crmField[T any](value T) crm.Field[T] {
	return crm.Field[T]{Set: true, Value: &value}
}

func TestCRMWithPostgres(t *testing.T) {
	dbURL := os.Getenv("BILLFLOW_CRM_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("set a disposable PostgreSQL integration URL")
	}
	parsed, err := url.Parse(dbURL)
	if err != nil || parsed.Path != "/billflow_crm_test" {
		t.Fatal("integration tests require the disposable billflow_crm_test database")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	db, err := database.Open(ctx, dbURL)
	if err != nil {
		t.Fatal("could not open test database")
	}
	defer db.Close()
	var count int64
	if err := db.QueryRow(ctx, "SELECT count(*) FROM companies").Scan(&count); err != nil || count != 0 {
		t.Fatal("integration database must have migration 1 applied and an empty companies table")
	}

	service := crm.New(database.NewCRM(db))
	company, err := service.CreateCompany(ctx, crm.CompanyInput{
		ContactInput: crm.ContactInput{Name: crmField(" Studio "), Phone: crmField(" +62 123 ")},
		LogoURL:      crmField("https://example.com/logo"),
	})
	if err != nil || company.Name != "Studio" || company.Phone == nil || *company.Phone != "+62 123" {
		t.Fatalf("company create failed: %v", err)
	}
	other, err := service.CreateCompany(ctx, crm.CompanyInput{ContactInput: crm.ContactInput{Name: crmField("Other")}})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := service.GetCompany(ctx, company.ID); err != nil || got.ID != company.ID {
		t.Fatalf("company lookup failed: %v", err)
	}
	if got, err := service.UpdateCompany(ctx, company.ID, crm.CompanyInput{LogoURL: crm.Field[string]{Set: true}}); err != nil ||
		got.LogoURL != nil || got.Phone == nil || *got.Phone != "+62 123" || got.UpdatedAt.Before(company.UpdatedAt) {
		t.Fatalf("company patch failed: %v", err)
	}
	if got, err := service.ListCompanies(ctx, 2, 1); err != nil || got.Pagination.Total != 2 ||
		len(got.Data) != 1 || got.Data[0].ID != other.ID {
		t.Fatalf("company pagination failed: %v", err)
	}

	input := crm.CustomerInput{
		CompanyID:    crmField(int64(999999)),
		ContactInput: crm.ContactInput{Name: crmField("Jo%an"), Email: crmField("sales@example.com")},
	}
	if _, err := service.CreateCustomer(ctx, input); !errors.Is(err, crm.ErrCompanyNotFound) {
		t.Fatalf("expected missing company, got %v", err)
	}
	input.CompanyID = crmField(company.ID)
	customer, err := service.CreateCustomer(ctx, input)
	if err != nil || customer.CompanyID != company.ID {
		t.Fatalf("customer create failed: %v", err)
	}
	input.CompanyID = crmField(other.ID)
	second, err := service.CreateCustomer(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	for _, search := range []string{"JO%", "EXAMPLE.COM"} {
		got, err := service.ListCustomers(ctx, crm.CustomerFilter{CompanyID: &company.ID, Search: search}, 1, 10)
		if err != nil || len(got.Data) != 1 || got.Data[0].ID != customer.ID || got.Pagination.Total != 1 {
			t.Fatalf("filtered customer search failed: %v", err)
		}
	}
	got, err := service.ListCustomers(ctx, crm.CustomerFilter{Search: "_"}, 1, 10)
	if err != nil || got.Pagination.Total != 0 || len(got.Data) != 0 {
		t.Fatalf("customer search treated underscore as a wildcard: %v", err)
	}
	got, err = service.ListCustomers(ctx, crm.CustomerFilter{}, 9, 1)
	if err != nil || got.Pagination.Total != 2 || len(got.Data) != 0 {
		t.Fatalf("empty customer page lost its total: %v", err)
	}
	if got, err := service.UpdateCustomer(ctx, second.ID, crm.CustomerInput{CompanyID: crmField(company.ID)}); err != nil || got.CompanyID != company.ID {
		t.Fatalf("unbilled customer reassignment failed: %v", err)
	}
	if _, err := service.UpdateCustomer(ctx, second.ID, crm.CustomerInput{CompanyID: crmField(int64(999999))}); !errors.Is(err, crm.ErrCompanyNotFound) {
		t.Fatalf("expected missing company on patch, got %v", err)
	}
	if err := service.DeleteCustomer(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.GetCustomer(ctx, second.ID); !errors.Is(err, crm.ErrNotFound) {
		t.Fatalf("expected missing deleted customer, got %v", err)
	}

	if _, err := db.Exec(ctx, "INSERT INTO transactions (company_id, customer_id, invoice_number, total_amount) VALUES ($1, $2, $3, $4)",
		company.ID, customer.ID, "CRM-TEST-1", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := service.UpdateCustomer(ctx, customer.ID, crm.CustomerInput{CompanyID: crmField(other.ID)}); !errors.Is(err, crm.ErrConflict) {
		t.Fatalf("expected billed customer reassignment conflict, got %v", err)
	}
	if err := service.DeleteCustomer(ctx, customer.ID); !errors.Is(err, crm.ErrConflict) {
		t.Fatalf("expected restricted customer delete, got %v", err)
	}
	if err := service.DeleteCompany(ctx, company.ID); !errors.Is(err, crm.ErrConflict) {
		t.Fatalf("expected restricted company delete, got %v", err)
	}
	if err := service.DeleteCompany(ctx, other.ID); err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteCompany(ctx, other.ID); !errors.Is(err, crm.ErrNotFound) {
		t.Fatalf("expected missing company on repeated delete, got %v", err)
	}
}
