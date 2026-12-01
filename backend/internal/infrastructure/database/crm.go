package database

import (
	"context"
	"errors"

	"billflow/backend/internal/domain"
	"billflow/backend/internal/usecase/crm"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type CRM struct{ pool *pgxpool.Pool }

func NewCRM(pool *pgxpool.Pool) *CRM { return &CRM{pool: pool} }

const companyColumns = "id, name, email, phone, address, logo_url, created_at, updated_at"
const customerColumns = "id, company_id, name, email, phone, address, created_at, updated_at"

func (r *CRM) CreateCompany(ctx context.Context, in crm.CompanyInput) (domain.Company, error) {
	return scanCompany(r.pool.QueryRow(ctx, `INSERT INTO companies (name, email, phone, address, logo_url)
 VALUES ($1, $2, $3, $4, $5) RETURNING `+companyColumns,
		in.Name.Value, in.Email.Value, in.Phone.Value, in.Address.Value, in.LogoURL.Value))
}

func (r *CRM) ListCompanies(ctx context.Context, limit, offset int64) ([]domain.Company, int64, error) {
	return readPage(ctx, r.pool, scanCompany, "SELECT count(*) FROM companies",
		"SELECT "+companyColumns+" FROM companies ORDER BY id LIMIT $1::bigint OFFSET $2::bigint",
		nil, limit, offset)
}

func (r *CRM) GetCompany(ctx context.Context, id int64) (domain.Company, error) {
	return scanCompany(r.pool.QueryRow(ctx, "SELECT "+companyColumns+" FROM companies WHERE id = $1", id))
}

func (r *CRM) UpdateCompany(ctx context.Context, id int64, in crm.CompanyInput) (domain.Company, error) {
	return scanCompany(r.pool.QueryRow(ctx, `UPDATE companies SET
 name = CASE WHEN $2::boolean THEN $3 ELSE name END,
 email = CASE WHEN $4::boolean THEN $5 ELSE email END,
 phone = CASE WHEN $6::boolean THEN $7 ELSE phone END,
 address = CASE WHEN $8::boolean THEN $9 ELSE address END,
 logo_url = CASE WHEN $10::boolean THEN $11 ELSE logo_url END
 WHERE id = $1 RETURNING `+companyColumns,
		id, in.Name.Set, in.Name.Value, in.Email.Set, in.Email.Value, in.Phone.Set, in.Phone.Value,
		in.Address.Set, in.Address.Value, in.LogoURL.Set, in.LogoURL.Value))
}

func (r *CRM) DeleteCompany(ctx context.Context, id int64) error {
	tag, err := r.pool.Exec(ctx, "DELETE FROM companies WHERE id = $1", id)
	return deleteResult(tag, err)
}

func (r *CRM) CreateCustomer(ctx context.Context, in crm.CustomerInput) (domain.Customer, error) {
	return scanCustomer(r.pool.QueryRow(ctx, `INSERT INTO customers (company_id, name, email, phone, address)
 VALUES ($1, $2, $3, $4, $5) RETURNING `+customerColumns,
		in.CompanyID.Value, in.Name.Value, in.Email.Value, in.Phone.Value, in.Address.Value))
}

func (r *CRM) ListCustomers(ctx context.Context, filter crm.CustomerFilter, limit, offset int64) ([]domain.Customer, int64, error) {
	const where = ` FROM customers WHERE ($1::bigint IS NULL OR company_id = $1)
 AND ($2::text = '' OR strpos(lower(name), lower($2)) > 0 OR strpos(lower(email), lower($2)) > 0)`
	return readPage(ctx, r.pool, scanCustomer, "SELECT count(*)"+where,
		"SELECT "+customerColumns+where+" ORDER BY id LIMIT $3::bigint OFFSET $4::bigint",
		[]any{filter.CompanyID, filter.Search}, limit, offset)
}

func (r *CRM) GetCustomer(ctx context.Context, id int64) (domain.Customer, error) {
	return scanCustomer(r.pool.QueryRow(ctx, "SELECT "+customerColumns+" FROM customers WHERE id = $1", id))
}

func (r *CRM) UpdateCustomer(ctx context.Context, id int64, in crm.CustomerInput) (domain.Customer, error) {
	return scanCustomer(r.pool.QueryRow(ctx, `UPDATE customers SET
 company_id = CASE WHEN $2::boolean THEN $3 ELSE company_id END,
 name = CASE WHEN $4::boolean THEN $5 ELSE name END,
 email = CASE WHEN $6::boolean THEN $7 ELSE email END,
 phone = CASE WHEN $8::boolean THEN $9 ELSE phone END,
 address = CASE WHEN $10::boolean THEN $11 ELSE address END
 WHERE id = $1 RETURNING `+customerColumns,
		id, in.CompanyID.Set, in.CompanyID.Value, in.Name.Set, in.Name.Value, in.Email.Set, in.Email.Value,
		in.Phone.Set, in.Phone.Value, in.Address.Set, in.Address.Value))
}

func (r *CRM) DeleteCustomer(ctx context.Context, id int64) error {
	tag, err := r.pool.Exec(ctx, "DELETE FROM customers WHERE id = $1", id)
	return deleteResult(tag, err)
}

func scanCompany(row pgx.Row) (domain.Company, error) {
	var c domain.Company
	err := row.Scan(&c.ID, &c.Name, &c.Email, &c.Phone, &c.Address, &c.LogoURL, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = crm.ErrNotFound
	}
	return c, err
}

func scanCustomer(row pgx.Row) (domain.Customer, error) {
	var c domain.Customer
	err := row.Scan(&c.ID, &c.CompanyID, &c.Name, &c.Email, &c.Phone, &c.Address, &c.CreatedAt, &c.UpdatedAt)
	var dbErr *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		err = crm.ErrNotFound
	case errors.As(err, &dbErr) && dbErr.Code == "23503":
		switch dbErr.ConstraintName {
		case "customers_company_fk":
			err = crm.ErrCompanyNotFound
		case "transactions_customer_company_fk":
			err = crm.ErrConflict
		}
	}
	return c, err
}

func deleteResult(tag pgconn.CommandTag, err error) error {
	var dbErr *pgconn.PgError
	switch {
	case errors.As(err, &dbErr) && dbErr.Code == "23503":
		return crm.ErrConflict
	case err != nil:
		return err
	case tag.RowsAffected() == 0:
		return crm.ErrNotFound
	default:
		return nil
	}
}

func readPage[T any](ctx context.Context, pool *pgxpool.Pool, scan func(pgx.Row) (T, error),
	countSQL, pageSQL string, filters []any, limit, offset int64) ([]T, int64, error) {
	// Keep the count and data on the same snapshot, even for an empty page.
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback(ctx)
	var total int64
	if err := tx.QueryRow(ctx, countSQL, filters...).Scan(&total); err != nil {
		return nil, 0, err
	}

	rows, err := tx.Query(ctx, pageSQL, append(filters, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	data, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (T, error) { return scan(row) })
	if err != nil {
		return nil, 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, 0, err
	}
	return data, total, nil
}
