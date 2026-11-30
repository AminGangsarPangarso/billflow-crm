package router

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"billflow/backend/internal/delivery/http/handler"
	"billflow/backend/internal/domain"
	"billflow/backend/internal/infrastructure/security"
	"billflow/backend/internal/usecase/auth"
)

type testUsers struct{ user domain.User }

func (r *testUsers) FindByEmail(_ context.Context, email string) (domain.User, error) {
	if !strings.EqualFold(r.user.Email, email) {
		return domain.User{}, domain.ErrUserNotFound
	}
	return r.user, nil
}

func (r *testUsers) FindByID(_ context.Context, id int64) (domain.User, error) {
	if id != r.user.ID {
		return domain.User{}, domain.ErrUserNotFound
	}
	return r.user, nil
}

func (r *testUsers) CreateInitialAdmin(_ context.Context, name, email, hash string) (domain.User, error) {
	if r.user.Role == domain.RoleAdmin {
		return domain.User{}, domain.ErrAdminExists
	}
	r.user = domain.User{ID: 1, Name: name, Email: email, PasswordHash: hash, Role: domain.RoleAdmin}
	return r.user, nil
}

type testSessions map[string]int64

func (s testSessions) Create(_ context.Context, digest string, userID int64, _ time.Duration) error {
	s[digest] = userID
	return nil
}

func (s testSessions) Rotate(_ context.Context, old, next string, _ time.Duration) (int64, error) {
	userID, ok := s[old]
	if !ok {
		return 0, auth.ErrSessionMissing
	}
	delete(s, old)
	s[next] = userID
	return userID, nil
}

func (s testSessions) Revoke(_ context.Context, digest string) error {
	delete(s, digest)
	return nil
}

type testLimiter struct{ allowed bool }

func (l *testLimiter) AllowLogin(context.Context, string) (bool, error) { return l.allowed, nil }

func TestAuthRoutes(t *testing.T) {
	users := &testUsers{}
	passwords := security.Argon2id{}
	const password = "unit-test-fixture-only"
	user, err := auth.BootstrapAdmin(t.Context(), users, passwords, "Admin", "admin@example.com", []byte(password))
	if err != nil || user.Role != domain.RoleAdmin || user.PasswordHash == password || user.PasswordHash == "" {
		t.Fatal("bootstrap did not create an admin with a hashed password")
	}
	key := bytes.Repeat([]byte{1}, 32)
	signer := security.NewJWT(key, "unit-test", time.Minute)
	service, err := auth.New(users, passwords, signer, testSessions{}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	limiter := &testLimiter{allowed: true}
	h := handler.NewAuth(service, limiter)
	app := New(nil, nil)
	RegisterAuth(app, h)
	app.Get("/admin-only", h.RequireAuthentication, handler.RequireRole(domain.RoleAdmin), h.Me)

	request := func(t *testing.T, method, path, body, bearer string, want int) map[string]any {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("%s %s: got %d, want %d", method, path, res.StatusCode, want)
		}
		if strings.HasPrefix(path, "/v1/auth/") && res.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("missing no-store")
		}
		var payload map[string]any
		if err := json.NewDecoder(res.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		return payload
	}
	const login = "/v1/auth/login"
	const refresh = "/v1/auth/refresh"
	const logout = "/v1/auth/logout"
	const me = "/v1/auth/me"
	const validLogin = `{"email":"ADMIN@example.com","password":"unit-test-fixture-only"}`

	t.Run("malformed login", func(t *testing.T) {
		for _, body := range []string{
			`{"email":`, `{"email":"a@b","password":"p","role":"admin"}`,
			`{"email":"a@b","email":"b@a","password":"p"}`, `{"email":"a@b","password":null}`,
			validLogin + " {}", `{"email":"a@b"}`,
		} {
			request(t, "POST", login, body, "", 400)
		}
	})
	t.Run("invalid password and unknown email", func(t *testing.T) {
		wrong := request(t, "POST", login, `{"email":"admin@example.com","password":"wrong"}`, "", 401)
		unknown := request(t, "POST", login, `{"email":"unknown@example.com","password":"wrong"}`, "", 401)
		if wrong["error"] != unknown["error"] {
			t.Fatal("login error reveals whether the account exists")
		}
	})
	t.Run("login rate limit", func(t *testing.T) {
		limiter.allowed = false
		defer func() { limiter.allowed = true }()
		request(t, "POST", login, validLogin, "", 429)
	})
	t.Run("invalid access tokens", func(t *testing.T) {
		invalidSigners := []*security.JWT{
			security.NewJWT(key, "unit-test", -time.Minute),
			security.NewJWT(bytes.Repeat([]byte{2}, 32), "unit-test", time.Minute),
			security.NewJWT(key, "other-issuer", time.Minute),
		}
		request(t, "GET", me, "", "", 401)
		request(t, "GET", me, "", "malformed", 401)
		for _, invalid := range invalidSigners {
			token, _, err := invalid.Issue(1)
			if err != nil {
				t.Fatal(err)
			}
			request(t, "GET", me, "", token, 401)
		}
	})
	t.Run("login, role checks, rotation, reuse, and logout", func(t *testing.T) {
		response := request(t, "POST", login, validLogin, "", 200)
		profile, ok := response["user"].(map[string]any)
		if !ok || len(profile) != 4 || profile["role"] != "admin" || profile["email"] != user.Email {
			t.Fatal("unexpected public user DTO")
		}
		access, ok := response["access_token"].(string)
		if !ok || access == "" || response["access_expires_at"] == nil || response["refresh_expires_in"] != float64(3600) {
			t.Fatal("missing access token or expiration information")
		}
		current, ok := response["refresh_token"].(string)
		if !ok || current == "" {
			t.Fatal("missing refresh token")
		}
		request(t, "GET", me, "", access, 200)
		request(t, "GET", "/admin-only", "", access, 200)
		users.user.Role = domain.RoleStaff
		request(t, "GET", "/admin-only", "", access, 403)

		body := `{"refresh_token":"` + current + `"}`
		rotated := request(t, "POST", refresh, body, "", 200)
		next, ok := rotated["refresh_token"].(string)
		if !ok || next == current || next == "" {
			t.Fatal("refresh token did not rotate")
		}
		request(t, "POST", refresh, body, "", 401)
		nextBody := `{"refresh_token":"` + next + `"}`
		request(t, "POST", logout, nextBody, "", 200)
		request(t, "POST", logout, nextBody, "", 200)
		request(t, "POST", refresh, nextBody, "", 401)
	})
}
