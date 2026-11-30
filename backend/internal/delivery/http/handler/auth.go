package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"strings"
	"time"
	"unicode/utf8"

	"billflow/backend/internal/domain"
	"billflow/backend/internal/usecase/auth"

	"github.com/gofiber/fiber/v2"
)

type LoginLimiter interface {
	AllowLogin(ctx context.Context, ip string) (bool, error)
}

type Auth struct {
	service *auth.Service
	limiter LoginLimiter
}

func NewAuth(service *auth.Service, limiter LoginLimiter) *Auth {
	return &Auth{service: service, limiter: limiter}
}

type PublicUser struct {
	ID    int64       `json:"id"`
	Name  string      `json:"name"`
	Email string      `json:"email"`
	Role  domain.Role `json:"role"`
}

func toPublicUser(user domain.User) PublicUser {
	return PublicUser{ID: user.ID, Name: user.Name, Email: user.Email, Role: user.Role}
}

type tokenResponse struct {
	AccessToken      string    `json:"access_token"`
	AccessExpiresAt  time.Time `json:"access_expires_at"`
	RefreshToken     string    `json:"refresh_token"`
	RefreshExpiresIn int64     `json:"refresh_expires_in"`
	TokenType        string    `json:"token_type"`
}

func toTokenResponse(tokens auth.Tokens) tokenResponse {
	return tokenResponse{
		AccessToken: tokens.AccessToken, AccessExpiresAt: tokens.AccessExpiresAt,
		RefreshToken: tokens.RefreshToken, RefreshExpiresIn: int64(tokens.RefreshTTL / time.Second),
		TokenType: "Bearer",
	}
}

func NoStore(c *fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.Next()
}

func (h *Auth) Login(c *fiber.Ctx) error {
	var email, password string
	if !readAuthBody(c, map[string]*string{"email": &email, "password": &password}) {
		return authError(c, auth.ErrInvalidInput)
	}
	ctx, cancel := context.WithTimeout(c.UserContext(), 4*time.Second)
	defer cancel()

	allowed, err := h.limiter.AllowLogin(ctx, c.IP())
	if err != nil {
		return authError(c, err)
	}
	if !allowed {
		c.Set("Retry-After", "60")
		return authError(c, auth.ErrBusy)
	}

	user, tokens, err := h.service.Login(ctx, email, []byte(password))
	if err != nil {
		return authError(c, err)
	}
	return c.JSON(struct {
		User PublicUser `json:"user"`
		tokenResponse
	}{User: toPublicUser(user), tokenResponse: toTokenResponse(tokens)})
}

func (h *Auth) Refresh(c *fiber.Ctx) error {
	var refreshToken string
	if !readAuthBody(c, map[string]*string{"refresh_token": &refreshToken}) {
		return authError(c, auth.ErrInvalidInput)
	}
	ctx, cancel := context.WithTimeout(c.UserContext(), 4*time.Second)
	defer cancel()

	tokens, err := h.service.Refresh(ctx, refreshToken)
	if err != nil {
		return authError(c, err)
	}
	return c.JSON(toTokenResponse(tokens))
}

func (h *Auth) Logout(c *fiber.Ctx) error {
	var refreshToken string
	if !readAuthBody(c, map[string]*string{"refresh_token": &refreshToken}) {
		return authError(c, auth.ErrInvalidInput)
	}
	ctx, cancel := context.WithTimeout(c.UserContext(), 4*time.Second)
	defer cancel()

	if err := h.service.Logout(ctx, refreshToken); err != nil {
		return authError(c, err)
	}
	return c.JSON(fiber.Map{"status": "ok"})
}

func (h *Auth) Me(c *fiber.Ctx) error {
	identity, ok := AuthenticatedUser(c)
	if !ok {
		return bearerError(c)
	}
	return c.JSON(identity)
}

func readAuthBody(c *fiber.Ctx, fields map[string]*string) bool {
	mediaType, _, err := mime.ParseMediaType(c.Get(fiber.HeaderContentType))
	// Authentication requests use small, uncompressed JSON bodies.
	if err != nil || mediaType != "application/json" || c.Get(fiber.HeaderContentEncoding) != "" {
		return false
	}
	body := c.BodyRaw()
	if len(body) > 8192 || !utf8.Valid(body) {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	opening, err := decoder.Token()
	if err != nil || opening != json.Delim('{') {
		return false
	}
	for decoder.More() {
		name, err := decoder.Token()
		if err != nil {
			return false
		}
		key, ok := name.(string)
		target, exists := fields[key]
		if !ok || !exists || *target != "" {
			return false
		}
		if err := decoder.Decode(target); err != nil || *target == "" {
			return false
		}
	}
	closing, err := decoder.Token()
	if err != nil || closing != json.Delim('}') {
		return false
	}
	for _, value := range fields {
		if *value == "" {
			return false
		}
	}
	_, err = decoder.Token()
	return err == io.EOF
}

type identityKey struct{}

func AuthenticatedUser(c *fiber.Ctx) (PublicUser, bool) {
	user, ok := c.Locals(identityKey{}).(PublicUser)
	return user, ok
}

func (h *Auth) RequireAuthentication(c *fiber.Ctx) error {
	fields := strings.Fields(c.Get(fiber.HeaderAuthorization))
	if len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") || len(fields[1]) > 2048 {
		return bearerError(c)
	}

	ctx, cancel := context.WithTimeout(c.UserContext(), 4*time.Second)
	user, err := h.service.Authenticate(ctx, fields[1])
	cancel()
	if errors.Is(err, auth.ErrUnauthorized) {
		return bearerError(c)
	}
	if err != nil {
		return authError(c, err)
	}
	c.Locals(identityKey{}, toPublicUser(user))
	return c.Next()
}

func RequireRole(roles ...domain.Role) fiber.Handler {
	return func(c *fiber.Ctx) error {
		user, ok := AuthenticatedUser(c)
		if !ok {
			return bearerError(c)
		}
		for _, role := range roles {
			if user.Role == role {
				return c.Next()
			}
		}
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "forbidden"})
	}
}

func bearerError(c *fiber.Ctx) error {
	c.Set(fiber.HeaderWWWAuthenticate, "Bearer")
	return authError(c, auth.ErrUnauthorized)
}

func authError(c *fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, auth.ErrInvalidInput):
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request"})
	case errors.Is(err, auth.ErrUnauthorized):
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "invalid or expired credentials"})
	case errors.Is(err, auth.ErrBusy):
		return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{"error": "too many requests"})
	default:
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "internal server error"})
	}
}
