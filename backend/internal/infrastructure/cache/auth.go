package cache

import (
	"context"
	"errors"
	"strconv"
	"time"

	"billflow/backend/internal/usecase/auth"

	"github.com/redis/go-redis/v9"
)

const sessionPrefix = "billflow:auth:refresh:"

var rotateRefresh = redis.NewScript(`
local user = redis.call('GET', KEYS[1])
if not user then
    return false
end
local created = redis.call('SET', KEYS[2], user, 'PX', ARGV[1], 'NX')
if not created then
    return redis.error_reply('refresh digest already exists')
end
redis.call('DEL', KEYS[1])
return user
`)

var countLogin = redis.NewScript(`
local attempts = redis.call('INCR', KEYS[1])
if attempts == 1 then
    redis.call('EXPIRE', KEYS[1], ARGV[1])
end
return attempts
`)

type AuthStore struct {
	client *redis.Client
}

func NewAuthStore(client *redis.Client) *AuthStore {
	return &AuthStore{client: client}
}

func (s *AuthStore) Create(ctx context.Context, digest string, userID int64, ttl time.Duration) error {
	created, err := s.client.SetNX(ctx, sessionPrefix+digest, strconv.FormatInt(userID, 10), ttl).Result()
	if err != nil {
		return err
	}
	if !created {
		return errors.New("refresh digest already exists")
	}
	return nil
}

func (s *AuthStore) Rotate(ctx context.Context, currentDigest, nextDigest string, ttl time.Duration) (int64, error) {
	userID, err := rotateRefresh.Run(ctx, s.client, []string{sessionPrefix + currentDigest, sessionPrefix + nextDigest}, ttl.Milliseconds()).Int64()
	if errors.Is(err, redis.Nil) {
		return 0, auth.ErrSessionMissing
	}
	return userID, err
}

func (s *AuthStore) Revoke(ctx context.Context, digest string) error {
	return s.client.Del(ctx, sessionPrefix+digest).Err()
}

func (s *AuthStore) AllowLogin(ctx context.Context, ip string) (bool, error) {
	const limit, windowSeconds = 10, 60
	count, err := countLogin.Run(ctx, s.client, []string{"billflow:auth:login:" + ip}, windowSeconds).Int64()
	return count <= limit, err
}
