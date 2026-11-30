package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

type Auth struct {
	SigningKey []byte
	Issuer     string
	AccessTTL  time.Duration
	RefreshTTL time.Duration
}

func LoadAuth() (Auth, error) {
	encodedKey := os.Getenv("AUTH_JWT_SECRET")
	if encodedKey == "" {
		return Auth{}, errors.New("AUTH_JWT_SECRET is required")
	}
	key, err := base64.StdEncoding.Strict().DecodeString(encodedKey)
	if err != nil {
		return Auth{}, errors.New("AUTH_JWT_SECRET must use standard base64, including padding when required")
	}
	if len(key) < 32 {
		return Auth{}, errors.New("AUTH_JWT_SECRET must decode to at least 32 bytes")
	}
	issuer := strings.TrimSpace(os.Getenv("AUTH_JWT_ISSUER"))
	if issuer == "" {
		issuer = "billflow"
	}
	accessTTL, err := readDuration("AUTH_ACCESS_TTL", 15*time.Minute, time.Minute, time.Hour)
	if err != nil {
		return Auth{}, err
	}
	refreshTTL, err := readDuration("AUTH_REFRESH_TTL", 7*24*time.Hour, accessTTL, 30*24*time.Hour)
	if err != nil {
		return Auth{}, err
	}
	return Auth{SigningKey: key, Issuer: issuer, AccessTTL: accessTTL, RefreshTTL: refreshTTL}, nil
}

func readDuration(name string, fallback, min, max time.Duration) (time.Duration, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration < min || duration > max || duration%time.Second != 0 {
		return 0, fmt.Errorf("%s must be a whole-second Go duration from %s to %s", name, min, max)
	}
	return duration, nil
}
