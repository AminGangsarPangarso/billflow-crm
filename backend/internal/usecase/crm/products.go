package crm

import (
	"context"
	"strings"

	"billflow/backend/internal/domain"
)

type ProductInput struct {
	Name        Field[string]
	Description Field[string]
	Price       Field[int64]
	Type        Field[string]
}

type ProductFilter struct {
	Search string
	Type   *string
}

type ProductRepository interface {
	CreateProduct(context.Context, ProductInput) (domain.Product, error)
	ListProducts(context.Context, ProductFilter, int64, int64) ([]domain.Product, int64, error)
	GetProduct(context.Context, int64) (domain.Product, error)
	UpdateProduct(context.Context, int64, ProductInput) (domain.Product, error)
	DeleteProduct(context.Context, int64) error
}

type Products struct{ repo ProductRepository }

func NewProducts(repo ProductRepository) *Products { return &Products{repo: repo} }

func (s *Products) Create(ctx context.Context, input ProductInput) (domain.Product, error) {
	if err := input.validate(true); err != nil {
		return domain.Product{}, err
	}
	return s.repo.CreateProduct(ctx, input)
}

func (s *Products) List(ctx context.Context, filter ProductFilter, page, limit int64) (Page[domain.Product], error) {
	offset, err := pageOffset(page, limit)
	if err != nil {
		return Page[domain.Product]{}, err
	}
	filter.Search = strings.TrimSpace(filter.Search)
	if !validText(filter.Search) {
		return Page[domain.Product]{}, invalid("invalid product search")
	}
	if filter.Type != nil && !validProductType(*filter.Type) {
		return Page[domain.Product]{}, invalid("type must be product or service")
	}
	data, total, err := s.repo.ListProducts(ctx, filter, limit, offset)
	return makePage(data, page, limit, total), err
}

func (s *Products) Get(ctx context.Context, id int64) (domain.Product, error) {
	return s.repo.GetProduct(ctx, id)
}

func (s *Products) Update(ctx context.Context, id int64, input ProductInput) (domain.Product, error) {
	if err := input.validate(false); err != nil {
		return domain.Product{}, err
	}
	return s.repo.UpdateProduct(ctx, id, input)
}

func (s *Products) Delete(ctx context.Context, id int64) error {
	return s.repo.DeleteProduct(ctx, id)
}

func (input *ProductInput) validate(create bool) error {
	if !create && !input.Name.Set && !input.Description.Set && !input.Price.Set && !input.Type.Set {
		return invalid("supply at least one field")
	}
	if err := trimField(&input.Name, "name"); err != nil {
		return err
	}
	if (create || input.Name.Set) && input.Name.Value == nil {
		return invalid("name is required")
	}
	if err := trimField(&input.Description, "description"); err != nil {
		return err
	}
	if (create || input.Price.Set) && (input.Price.Value == nil || *input.Price.Value < 0) {
		return invalid("price must be a nonnegative integer")
	}
	if (create || input.Type.Set) && (input.Type.Value == nil || !validProductType(*input.Type.Value)) {
		return invalid("type must be product or service")
	}
	return nil
}

func validProductType(kind string) bool {
	return kind == domain.ProductTypeProduct || kind == domain.ProductTypeService
}
