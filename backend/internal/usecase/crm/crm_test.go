package crm

import (
	"context"
	"errors"
	"testing"

	"billflow/backend/internal/domain"
)

type validationRepo struct {
	Repository
	company  CompanyInput
	customer CustomerInput
}

func (r *validationRepo) CreateCompany(_ context.Context, in CompanyInput) (domain.Company, error) {
	r.company = in
	return domain.Company{}, nil
}

func (r *validationRepo) UpdateCustomer(_ context.Context, _ int64, in CustomerInput) (domain.Customer, error) {
	r.customer = in
	return domain.Customer{}, nil
}

func setField[T any](value T) Field[T] {
	return Field[T]{Set: true, Value: &value}
}

func TestCRMValidation(t *testing.T) {
	repo := &validationRepo{}
	service := New(repo)
	in := CompanyInput{ContactInput: ContactInput{
		Name: setField("  Studio  "), Email: setField(" contact@example.com "), Phone: setField("  "),
	}}
	if _, err := service.CreateCompany(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	if *repo.company.Name.Value != "Studio" || *repo.company.Email.Value != "contact@example.com" ||
		!repo.company.Phone.Set || repo.company.Phone.Value != nil {
		t.Fatal("contact normalization failed")
	}

	for _, invalid := range []CompanyInput{
		{},
		{ContactInput: ContactInput{Name: setField(" ")}},
		{ContactInput: ContactInput{Name: setField("Name"), Email: setField("invalid")}},
		{ContactInput: ContactInput{Name: setField("Name"), Address: setField("invalid\x00text")}},
		{ContactInput: ContactInput{Name: setField("Name")}, LogoURL: setField("file:///logo")},
	} {
		if _, err := service.CreateCompany(t.Context(), invalid); !errors.Is(err, ErrInvalid) {
			t.Fatalf("expected invalid company input, got %v", err)
		}
	}

	if _, err := service.CreateCustomer(t.Context(), CustomerInput{}); !errors.Is(err, ErrInvalid) {
		t.Fatal("expected missing company validation")
	}
	if _, err := service.UpdateCustomer(t.Context(), 1, CustomerInput{CompanyID: Field[int64]{Set: true}}); !errors.Is(err, ErrInvalid) {
		t.Fatal("expected null company validation")
	}
	patch := CustomerInput{ContactInput: ContactInput{Email: Field[string]{Set: true}}}
	if _, err := service.UpdateCustomer(t.Context(), 1, patch); err != nil ||
		!repo.customer.Email.Set || repo.customer.Email.Value != nil || repo.customer.Name.Set {
		t.Fatal("patch lost the distinction between omitted and null fields")
	}
}
