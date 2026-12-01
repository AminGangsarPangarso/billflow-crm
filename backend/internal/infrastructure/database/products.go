package database

import (
	"context"
	"errors"

	"billflow/backend/internal/domain"
	"billflow/backend/internal/usecase/crm"

	"github.com/jackc/pgx/v5"
)

const productColumns = "id, name, description, price, type, created_at, updated_at"

func (r *CRM) CreateProduct(ctx context.Context, in crm.ProductInput) (domain.Product, error) {
	return scanProduct(r.pool.QueryRow(ctx, `INSERT INTO products (name, description, price, type)
 VALUES ($1, $2, $3, $4) RETURNING `+productColumns,
		in.Name.Value, in.Description.Value, in.Price.Value, in.Type.Value))
}

func (r *CRM) ListProducts(ctx context.Context, filter crm.ProductFilter, limit, offset int64) ([]domain.Product, int64, error) {
	const where = ` FROM products WHERE ($1::text IS NULL OR type = $1)
 AND ($2::text = '' OR strpos(lower(name), lower($2)) > 0)`
	return readPage(ctx, r.pool, scanProduct, "SELECT count(*)"+where,
		"SELECT "+productColumns+where+" ORDER BY id LIMIT $3::bigint OFFSET $4::bigint",
		[]any{filter.Type, filter.Search}, limit, offset)
}

func (r *CRM) GetProduct(ctx context.Context, id int64) (domain.Product, error) {
	return scanProduct(r.pool.QueryRow(ctx, "SELECT "+productColumns+" FROM products WHERE id = $1", id))
}

func (r *CRM) UpdateProduct(ctx context.Context, id int64, in crm.ProductInput) (domain.Product, error) {
	return scanProduct(r.pool.QueryRow(ctx, `UPDATE products SET
 name = CASE WHEN $2::boolean THEN $3 ELSE name END,
 description = CASE WHEN $4::boolean THEN $5 ELSE description END,
 price = CASE WHEN $6::boolean THEN $7 ELSE price END,
 type = CASE WHEN $8::boolean THEN $9 ELSE type END
 WHERE id = $1 RETURNING `+productColumns,
		id, in.Name.Set, in.Name.Value, in.Description.Set, in.Description.Value,
		in.Price.Set, in.Price.Value, in.Type.Set, in.Type.Value))
}

func (r *CRM) DeleteProduct(ctx context.Context, id int64) error {
	tag, err := r.pool.Exec(ctx, "DELETE FROM products WHERE id = $1", id)
	return deleteResult(tag, err)
}

func scanProduct(row pgx.Row) (domain.Product, error) {
	var product domain.Product
	err := row.Scan(&product.ID, &product.Name, &product.Description, &product.Price,
		&product.Type, &product.CreatedAt, &product.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = crm.ErrNotFound
	}
	return product, err
}
