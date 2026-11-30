package integration

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"testing"
	"time"

	"billflow/backend/internal/domain"
	"billflow/backend/internal/infrastructure/cache"
	"billflow/backend/internal/infrastructure/database"
	"billflow/backend/internal/infrastructure/security"
	"billflow/backend/internal/usecase/auth"
)

func TestAuthWithPostgresAndRedis(t *testing.T) {
	dbURL, redisURL := os.Getenv("BILLFLOW_TEST_DATABASE_URL"), os.Getenv("BILLFLOW_TEST_REDIS_URL")
	if dbURL == "" || redisURL == "" {
		t.Skip("set disposable PostgreSQL and Redis integration URLs")
	}
	parsed, err := url.Parse(dbURL)
	if err != nil || parsed.Path != "/billflow_auth_test" {
		t.Fatal("integration tests require the disposable billflow_auth_test database")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	db, err := database.Open(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRow(ctx, "SELECT count(*) FROM users").Scan(&count); err != nil || count != 0 {
		t.Fatal("integration database must have migration 1 applied and an empty users table")
	}
	redis, err := cache.Open(redisURL)
	if err != nil {
		t.Fatal(err)
	}
	defer redis.Close()
	users, store, passwords := database.NewUsers(db), cache.NewAuthStore(redis), security.Argon2id{}

	const password = "integration-test-fixture-only"
	if _, err := db.Exec(ctx, "INSERT INTO users (name, email, password_hash) VALUES ($1, $2, $3)",
		"Staff", "staff@example.com", "fixture"); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.BootstrapAdmin(ctx, users, passwords, "Admin", "STAFF@example.com", []byte(password)); !errors.Is(err, domain.ErrEmailTaken) {
		t.Fatalf("expected duplicate email error, got %v", err)
	}

	bootstrapResults := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := auth.BootstrapAdmin(ctx, users, passwords, "Admin", "admin@example.com", []byte(password))
			bootstrapResults <- err
		}()
	}
	successful, existing := 0, 0
	for range 2 {
		switch err := <-bootstrapResults; {
		case err == nil:
			successful++
		case errors.Is(err, domain.ErrAdminExists):
			existing++
		default:
			t.Fatalf("unexpected bootstrap error %v", err)
		}
	}
	if successful != 1 || existing != 1 {
		t.Fatal("expected exactly one admin bootstrap to succeed")
	}

	signer := security.NewJWT([]byte("integration-test-key-data-only-32"), "integration", time.Minute)
	service, err := auth.New(users, passwords, signer, store, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	user, tokens, err := service.Login(ctx, "ADMIN@example.com", []byte(password))
	if err != nil || user.Role != domain.RoleAdmin {
		t.Fatalf("admin login failed: %v", err)
	}

	raw, err := base64.RawURLEncoding.DecodeString(tokens.RefreshToken)
	if err != nil {
		t.Fatal("invalid refresh token encoding")
	}
	digest := sha256.Sum256(raw)
	key := "billflow:auth:refresh:" + hex.EncodeToString(digest[:])
	ttl, err := redis.PTTL(ctx, key).Result()
	if err != nil || ttl <= 0 || ttl > time.Minute {
		t.Fatal("expected a digest key with a finite TTL")
	}
	if count, err := redis.Exists(ctx, "billflow:auth:refresh:"+tokens.RefreshToken).Result(); err != nil || count != 0 {
		t.Fatal("raw refresh token appeared in Redis key")
	}

	type rotation struct {
		tokens auth.Tokens
		err    error
	}
	rotations := make(chan rotation, 2)
	for range 2 {
		go func() {
			rotated, err := service.Refresh(ctx, tokens.RefreshToken)
			rotations <- rotation{rotated, err}
		}()
	}
	var next string
	rejected := 0
	for range 2 {
		result := <-rotations
		switch {
		case result.err == nil && next == "":
			next = result.tokens.RefreshToken
		case errors.Is(result.err, auth.ErrUnauthorized):
			rejected++
		default:
			t.Fatalf("unexpected concurrent rotation outcome: %v", result.err)
		}
	}
	if rejected != 1 || next == "" || next == tokens.RefreshToken {
		t.Fatal("expected one refresh to rotate and one to be rejected")
	}
	if err := service.Logout(ctx, next); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Refresh(ctx, next); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal("logged-out token still usable")
	}
	for n := 1; n <= 11; n++ {
		allowed, err := store.AllowLogin(ctx, "192.0.2.1")
		if err != nil || allowed != (n <= 10) {
			t.Fatalf("unexpected login-limit result on attempt %d", n)
		}
	}
}
