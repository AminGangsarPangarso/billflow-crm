package crm

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/mail"
	"net/url"
	"strings"
	"unicode/utf8"

	"billflow/backend/internal/domain"
)

var (
	ErrInvalid         = errors.New("invalid request")
	ErrNotFound        = errors.New("record not found")
	ErrCompanyNotFound = errors.New("company_id does not reference an existing company")
	ErrConflict        = errors.New("record is referenced by dependent records")
)

// Field distinguishes an omitted field from an explicit null.
type Field[T any] struct {
	Set   bool
	Value *T
}

type ContactInput struct {
	Name    Field[string]
	Email   Field[string]
	Phone   Field[string]
	Address Field[string]
}

type CompanyInput struct {
	ContactInput
	LogoURL Field[string]
}

type CustomerInput struct {
	ContactInput
	CompanyID Field[int64]
}

type Pagination struct {
	Page  int64 `json:"page"`
	Limit int64 `json:"limit"`
	Total int64 `json:"total"`
}

type Page[T any] struct {
	Data       []T        `json:"data"`
	Pagination Pagination `json:"pagination"`
}

type CustomerFilter struct {
	CompanyID *int64
	Search    string
}

type Repository interface {
	CreateCompany(context.Context, CompanyInput) (domain.Company, error)
	ListCompanies(context.Context, int64, int64) ([]domain.Company, int64, error)
	GetCompany(context.Context, int64) (domain.Company, error)
	UpdateCompany(context.Context, int64, CompanyInput) (domain.Company, error)
	DeleteCompany(context.Context, int64) error
	CreateCustomer(context.Context, CustomerInput) (domain.Customer, error)
	ListCustomers(context.Context, CustomerFilter, int64, int64) ([]domain.Customer, int64, error)
	GetCustomer(context.Context, int64) (domain.Customer, error)
	UpdateCustomer(context.Context, int64, CustomerInput) (domain.Customer, error)
	DeleteCustomer(context.Context, int64) error
}

type Service struct{ repo Repository }

func New(repo Repository) *Service { return &Service{repo: repo} }

func (s *Service) CreateCompany(ctx context.Context, input CompanyInput) (domain.Company, error) {
	if err := input.validate(true); err != nil {
		return domain.Company{}, err
	}
	return s.repo.CreateCompany(ctx, input)
}

func (s *Service) ListCompanies(ctx context.Context, page, limit int64) (Page[domain.Company], error) {
	offset, err := pageOffset(page, limit)
	if err != nil {
		return Page[domain.Company]{}, err
	}
	rows, total, err := s.repo.ListCompanies(ctx, limit, offset)
	return makePage(rows, page, limit, total), err
}

func (s *Service) GetCompany(ctx context.Context, id int64) (domain.Company, error) {
	return s.repo.GetCompany(ctx, id)
}

func (s *Service) UpdateCompany(ctx context.Context, id int64, input CompanyInput) (domain.Company, error) {
	if err := input.validate(false); err != nil {
		return domain.Company{}, err
	}
	return s.repo.UpdateCompany(ctx, id, input)
}

func (s *Service) DeleteCompany(ctx context.Context, id int64) error {
	return s.repo.DeleteCompany(ctx, id)
}

func (s *Service) CreateCustomer(ctx context.Context, input CustomerInput) (domain.Customer, error) {
	if err := input.validate(true); err != nil {
		return domain.Customer{}, err
	}
	return s.repo.CreateCustomer(ctx, input)
}

func (s *Service) ListCustomers(ctx context.Context, filter CustomerFilter, page, limit int64) (Page[domain.Customer], error) {
	offset, err := pageOffset(page, limit)
	if err != nil {
		return Page[domain.Customer]{}, err
	}
	filter.Search = strings.TrimSpace(filter.Search)
	if !validText(filter.Search) || (filter.CompanyID != nil && *filter.CompanyID <= 0) {
		return Page[domain.Customer]{}, invalid("invalid customer filter")
	}
	rows, total, err := s.repo.ListCustomers(ctx, filter, limit, offset)
	return makePage(rows, page, limit, total), err
}

func (s *Service) GetCustomer(ctx context.Context, id int64) (domain.Customer, error) {
	return s.repo.GetCustomer(ctx, id)
}

func (s *Service) UpdateCustomer(ctx context.Context, id int64, input CustomerInput) (domain.Customer, error) {
	if err := input.validate(false); err != nil {
		return domain.Customer{}, err
	}
	return s.repo.UpdateCustomer(ctx, id, input)
}

func (s *Service) DeleteCustomer(ctx context.Context, id int64) error {
	return s.repo.DeleteCustomer(ctx, id)
}

func (input *CompanyInput) validate(create bool) error {
	if err := input.ContactInput.validate(create); err != nil {
		return err
	}
	if !create && !input.ContactInput.hasFields() && !input.LogoURL.Set {
		return invalid("supply at least one field")
	}
	if err := trimField(&input.LogoURL, "logo_url"); err != nil {
		return err
	}
	if input.LogoURL.Value != nil {
		parsed, err := url.Parse(*input.LogoURL.Value)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" || parsed.User != nil {
			return invalid("logo_url must be an HTTP or HTTPS URL")
		}
	}
	return nil
}

func (input *CustomerInput) validate(create bool) error {
	if (create || input.CompanyID.Set) && (input.CompanyID.Value == nil || *input.CompanyID.Value <= 0) {
		return invalid("company_id must be a positive integer")
	}
	if !create && !input.ContactInput.hasFields() && !input.CompanyID.Set {
		return invalid("supply at least one field")
	}
	return input.ContactInput.validate(create)
}

func (input ContactInput) hasFields() bool {
	return input.Name.Set || input.Email.Set || input.Phone.Set || input.Address.Set
}

func (input *ContactInput) validate(create bool) error {
	for _, field := range []struct {
		name  string
		field *Field[string]
	}{{"name", &input.Name}, {"email", &input.Email}, {"phone", &input.Phone}, {"address", &input.Address}} {
		if err := trimField(field.field, field.name); err != nil {
			return err
		}
	}
	if (create || input.Name.Set) && input.Name.Value == nil {
		return invalid("name is required")
	}
	if input.Email.Value != nil {
		email := *input.Email.Value
		parsed, err := mail.ParseAddress(email)
		if err != nil || parsed.Address != email || parsed.Name != "" || len(email) > 254 {
			return invalid("email must be a valid address")
		}
	}
	return nil
}

func trimField(field *Field[string], name string) error {
	if field.Value == nil {
		return nil
	}
	value := strings.TrimSpace(*field.Value)
	if !validText(value) {
		return invalid(name + " contains invalid text")
	}
	if value == "" {
		field.Value = nil
	} else {
		field.Value = &value
	}
	return nil
}

func validText(value string) bool {
	return utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}

func invalid(message string) error {
	return fmt.Errorf("%w: %s", ErrInvalid, message)
}

func pageOffset(page, limit int64) (int64, error) {
	if page < 1 || limit < 1 || limit > 100 || page-1 > math.MaxInt64/limit {
		return 0, invalid("page must be positive and limit must be between 1 and 100")
	}
	return (page - 1) * limit, nil
}

func makePage[T any](data []T, page, limit, total int64) Page[T] {
	if data == nil {
		data = []T{}
	}
	return Page[T]{Data: data, Pagination: Pagination{Page: page, Limit: limit, Total: total}}
}
