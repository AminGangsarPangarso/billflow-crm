package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"billflow/backend/internal/domain"
)

var (
	ErrInvalidInput   = errors.New("invalid authentication input")
	ErrUnauthorized   = errors.New("invalid or expired credentials")
	ErrSessionMissing = errors.New("refresh session missing")
	ErrBusy           = errors.New("authentication capacity exceeded")
)

const refreshTokenBytes = 32

type Passwords interface {
	Hash(password []byte) (string, error)
	Verify(password []byte, encoded string) (bool, error)
}

type AccessTokens interface {
	Issue(userID int64) (token string, expiresAt time.Time, err error)
	Verify(token string) (userID int64, err error)
}

type Sessions interface {
	Create(ctx context.Context, digest string, userID int64, ttl time.Duration) error
	Rotate(ctx context.Context, currentDigest, nextDigest string, ttl time.Duration) (int64, error)
	Revoke(ctx context.Context, digest string) error
}

type Tokens struct {
	AccessToken     string
	AccessExpiresAt time.Time
	RefreshToken    string
	RefreshTTL      time.Duration
}

type Service struct {
	users      domain.UserRepository
	passwords  Passwords
	access     AccessTokens
	sessions   Sessions
	refreshTTL time.Duration
	dummyHash  string
	hashSlots  chan struct{}
}

func New(users domain.UserRepository, passwords Passwords, access AccessTokens, sessions Sessions, refreshTTL time.Duration) (*Service, error) {
	dummyHash, err := passwords.Hash([]byte(rand.Text()))
	if err != nil {
		return nil, err
	}
	return &Service{
		users: users, passwords: passwords, access: access, sessions: sessions,
		refreshTTL: refreshTTL, dummyHash: dummyHash, hashSlots: make(chan struct{}, 4),
	}, nil
}

func (s *Service) Login(ctx context.Context, email string, password []byte) (domain.User, Tokens, error) {
	email, valid := normalizeEmail(email)
	if !valid || len(password) == 0 || len(password) > 1024 {
		return domain.User{}, Tokens{}, ErrInvalidInput
	}
	user, err := s.users.FindByEmail(ctx, email)
	if err != nil && !errors.Is(err, domain.ErrUserNotFound) {
		return domain.User{}, Tokens{}, err
	}
	found := err == nil
	hash := s.dummyHash
	if found {
		hash = user.PasswordHash
	}
	matches, err := s.verifyPassword(ctx, password, hash)
	if err != nil {
		return domain.User{}, Tokens{}, err
	}
	if !matches || !found {
		return domain.User{}, Tokens{}, ErrUnauthorized
	}

	tokens, digest, err := s.newRefresh()
	if err != nil {
		return domain.User{}, Tokens{}, err
	}
	if err := s.issueAccess(user.ID, &tokens); err != nil {
		return domain.User{}, Tokens{}, err
	}
	if err := s.sessions.Create(ctx, digest, user.ID, s.refreshTTL); err != nil {
		return domain.User{}, Tokens{}, err
	}
	return user, tokens, nil
}

func (s *Service) verifyPassword(ctx context.Context, password []byte, hash string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	select {
	case s.hashSlots <- struct{}{}:
		defer func() { <-s.hashSlots }()
	default:
		return false, ErrBusy
	}

	matches, err := s.passwords.Verify(password, hash)
	if err != nil {
		// An invalid stored hash still takes the slow path and receives the same response.
		_, _ = s.passwords.Verify(password, s.dummyHash)
		return false, ctx.Err()
	}
	return matches, ctx.Err()
}

func (s *Service) Refresh(ctx context.Context, current string) (Tokens, error) {
	oldDigest, ok := refreshDigest(current)
	if !ok {
		return Tokens{}, ErrUnauthorized
	}
	tokens, newDigest, err := s.newRefresh()
	if err != nil {
		return Tokens{}, err
	}
	userID, err := s.sessions.Rotate(ctx, oldDigest, newDigest, s.refreshTTL)
	if errors.Is(err, ErrSessionMissing) {
		return Tokens{}, ErrUnauthorized
	}
	if err != nil {
		return Tokens{}, err
	}
	if _, err := s.findActiveUser(ctx, userID); err != nil {
		return Tokens{}, err
	}
	if err := s.issueAccess(userID, &tokens); err != nil {
		return Tokens{}, err
	}
	return tokens, nil
}

func (s *Service) Logout(ctx context.Context, token string) error {
	digest, ok := refreshDigest(token)
	if !ok {
		return ErrUnauthorized
	}
	return s.sessions.Revoke(ctx, digest)
}

func (s *Service) Authenticate(ctx context.Context, token string) (domain.User, error) {
	id, err := s.access.Verify(token)
	if err != nil {
		return domain.User{}, ErrUnauthorized
	}
	return s.findActiveUser(ctx, id)
}

func (s *Service) findActiveUser(ctx context.Context, id int64) (domain.User, error) {
	user, err := s.users.FindByID(ctx, id)
	if errors.Is(err, domain.ErrUserNotFound) {
		return domain.User{}, ErrUnauthorized
	}
	return user, err
}

func (s *Service) issueAccess(userID int64, tokens *Tokens) error {
	var err error
	tokens.AccessToken, tokens.AccessExpiresAt, err = s.access.Issue(userID)
	return err
}

func (s *Service) newRefresh() (Tokens, string, error) {
	var random [refreshTokenBytes]byte
	if _, err := rand.Read(random[:]); err != nil {
		return Tokens{}, "", err
	}
	token := base64.RawURLEncoding.EncodeToString(random[:])
	return Tokens{RefreshToken: token, RefreshTTL: s.refreshTTL}, hashRefresh(random[:]), nil
}

func refreshDigest(token string) (string, bool) {
	if len(token) != base64.RawURLEncoding.EncodedLen(refreshTokenBytes) {
		return "", false
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(decoded) != refreshTokenBytes {
		return "", false
	}
	return hashRefresh(decoded), true
}

func hashRefresh(raw []byte) string {
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:])
}

func normalizeEmail(input string) (string, bool) {
	email := strings.TrimSpace(input)
	if len(email) > 254 || strings.ContainsAny(email, " \t\r\n") {
		return "", false
	}
	address, err := mail.ParseAddress(email)
	if err != nil || address.Name != "" || address.Address != email {
		return "", false
	}
	return email, true
}

func BootstrapAdmin(ctx context.Context, users domain.UserRepository, passwords Passwords, name, email string, password []byte) (domain.User, error) {
	name = strings.TrimSpace(name)
	email, valid := normalizeEmail(email)
	if !valid || name == "" || len(name) > 200 || strings.ContainsRune(name, 0) ||
		len(password) > 1024 || !utf8.Valid(password) || utf8.RuneCount(password) < 15 {
		return domain.User{}, ErrInvalidInput
	}
	hash, err := passwords.Hash(password)
	if err != nil {
		return domain.User{}, err
	}
	return users.CreateInitialAdmin(ctx, name, email, hash)
}
