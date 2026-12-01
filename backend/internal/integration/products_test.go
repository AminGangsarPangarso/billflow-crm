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

func productField[T any](v T) crm.Field[T] { return crm.Field[T]{Set: true, Value: &v} }

func TestProductsWithPostgres(t *testing.T) {
	dsn := os.Getenv("BILLFLOW_PRODUCTS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set a disposable PostgreSQL integration URL")
	}
	parsed, err := url.Parse(dsn)
	if err != nil || parsed.Path != "/billflow_products_test" {
		t.Fatal("integration test requires the disposable billflow_products_test database")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	db, err := database.Open(ctx, dsn)
	if err != nil {
		t.Fatal("could not open test database")
	}
	defer db.Close()
	var dbName string
	var count int64
	if err := db.QueryRow(ctx, "SELECT current_database(), count(*) FROM products").Scan(&dbName, &count); err != nil || dbName != "billflow_products_test" || count != 0 {
		t.Fatal("test database must have migration 1 and an empty products table")
	}

	service := crm.NewProducts(database.NewCRM(db))
	create := func(name, kind string, price int64) int64 {
		t.Helper()
		product, err := service.Create(ctx, crm.ProductInput{
			Name: productField(name), Type: productField(kind), Price: productField(price), Description: productField(" useful "),
		})
		if err != nil || product.ID <= 0 || product.CreatedAt.IsZero() || product.UpdatedAt.IsZero() ||
			product.Description == nil || *product.Description != "useful" || product.Price != price {
			t.Fatalf("create failed: %v", err)
		}
		return product.ID
	}
	first := create(" Blue% Book ", "product", 1500)
	second := create("Blue Consulting", "service", 0)
	third := create("Blue Printing", "service", 9223372036854775807)
	detail, err := service.Get(ctx, first)
	if err != nil || detail.Name != "Blue% Book" {
		t.Fatalf("detail failed: %v", err)
	}
	kind := "service"
	for _, tt := range []struct {
		filter                 crm.ProductFilter
		page, limit, total, id int64
	}{
		{crm.ProductFilter{}, 1, 1, 3, first},
		{crm.ProductFilter{Search: " blue% "}, 1, 10, 1, first},
		{crm.ProductFilter{Type: &kind}, 1, 1, 2, second},
		{crm.ProductFilter{Type: &kind, Search: "BLUE"}, 2, 1, 2, third},
		{crm.ProductFilter{}, 9, 1, 3, 0},
	} {
		got, err := service.List(ctx, tt.filter, tt.page, tt.limit)
		if err != nil || got.Pagination.Total != tt.total {
			t.Fatalf("unexpected list result: %v", err)
		}
		if tt.id == 0 && len(got.Data) != 0 || tt.id != 0 && (len(got.Data) != 1 || got.Data[0].ID != tt.id) {
			t.Fatal("unexpected product order, filter or page")
		}
	}

	var company, customer, invoice int64
	if err := db.QueryRow(ctx, "INSERT INTO companies (name) VALUES ('fixture') RETURNING id").Scan(&company); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "INSERT INTO customers (company_id,name) VALUES ($1,'fixture') RETURNING id", company).Scan(&customer); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, "INSERT INTO transactions (company_id,customer_id,invoice_number,total_amount) VALUES ($1,$2,'PRODUCT-TEST-1',3000) RETURNING id", company, customer).Scan(&invoice); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "INSERT INTO transaction_items (transaction_id,product_id,quantity,price) VALUES ($1,$2,2,1500)", invoice, first); err != nil {
		t.Fatal(err)
	}

	updated, err := service.Update(ctx, first, crm.ProductInput{Price: productField(int64(2500)), Description: crm.Field[string]{Set: true}})
	if err != nil || updated.Description != nil || updated.Price != 2500 || updated.Name != detail.Name ||
		updated.Type != detail.Type || !updated.CreatedAt.Equal(detail.CreatedAt) || updated.UpdatedAt.Before(detail.UpdatedAt) {
		t.Fatalf("unexpected patch: %v", err)
	}
	if err := service.Delete(ctx, first); !errors.Is(err, crm.ErrConflict) {
		t.Fatalf("expected restricted delete, got %v", err)
	}
	var price, subtotal int64
	if err := db.QueryRow(ctx, "SELECT price,subtotal FROM transaction_items WHERE transaction_id=$1 AND product_id=$2", invoice, first).Scan(&price, &subtotal); err != nil || price != 1500 || subtotal != 3000 {
		t.Fatal("invoice price snapshot changed or disappeared")
	}
	if err := service.Delete(ctx, second); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Get(ctx, second); !errors.Is(err, crm.ErrNotFound) {
		t.Fatalf("expected missing product, got %v", err)
	}
}
