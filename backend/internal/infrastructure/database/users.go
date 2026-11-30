package database

import (
	"context"
	"errors"

	"billflow/backend/internal/domain"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const userColumns = "id, name, email, password_hash, role, created_at, updated_at"

type Users struct {
	pool *pgxpool.Pool
}

func NewUsers(pool *pgxpool.Pool) *Users {
	return &Users{pool: pool}
}

func (r *Users) FindByEmail(ctx context.Context, email string) (domain.User, error) {
	return scanUser(r.pool.QueryRow(ctx, "SELECT "+userColumns+" FROM users WHERE lower(email) = lower($1)", email))
}

func (r *Users) FindByID(ctx context.Context, id int64) (domain.User, error) {
	return scanUser(r.pool.QueryRow(ctx, "SELECT "+userColumns+" FROM users WHERE id = $1", id))
}

func (r *Users) CreateInitialAdmin(ctx context.Context, name, email, passwordHash string) (domain.User, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return domain.User{}, err
	}
	defer tx.Rollback(ctx)

	// Serialize bootstrap commands, including when there are no rows to lock.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(128829212, 1)"); err != nil {
		return domain.User{}, err
	}

	var exists bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM users WHERE role = $1)", domain.RoleAdmin).Scan(&exists); err != nil {
		return domain.User{}, err
	}
	if exists {
		return domain.User{}, domain.ErrAdminExists
	}

	user, err := scanUser(tx.QueryRow(ctx,
		"INSERT INTO users (name, email, password_hash, role) VALUES ($1, $2, $3, $4) RETURNING "+userColumns,
		name, email, passwordHash, domain.RoleAdmin))
	if err != nil {
		var dbErr *pgconn.PgError
		if errors.As(err, &dbErr) && dbErr.Code == "23505" && dbErr.ConstraintName == "users_email_unique_idx" {
			return domain.User{}, domain.ErrEmailTaken
		}
		return domain.User{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.User{}, err
	}
	return user, nil
}

func scanUser(row pgx.Row) (domain.User, error) {
	var user domain.User
	err := row.Scan(&user.ID, &user.Name, &user.Email, &user.PasswordHash, &user.Role, &user.CreatedAt, &user.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.User{}, domain.ErrUserNotFound
	}
	return user, err
}
