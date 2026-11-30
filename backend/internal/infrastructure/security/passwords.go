package security

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	argonMemoryKiB   = 19 * 1024
	argonPasses      = 2
	argonParallelism = 1
	argonSaltBytes   = 16
	argonHashBytes   = 32
	argonPrefix      = "$argon2id$v=19$m=19456,t=2,p=1$"
)

type Argon2id struct{}

func (Argon2id) Hash(password []byte) (string, error) {
	var salt [argonSaltBytes]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return "", err
	}
	digest := argon2.IDKey(password, salt[:], argonPasses, argonMemoryKiB, argonParallelism, argonHashBytes)
	return argonPrefix + base64.RawStdEncoding.EncodeToString(salt[:]) + "$" +
		base64.RawStdEncoding.EncodeToString(digest), nil
}

func (Argon2id) Verify(password []byte, encoded string) (bool, error) {
	data, ok := strings.CutPrefix(encoded, argonPrefix)
	saltText, hashText, separated := strings.Cut(data, "$")
	if !ok || !separated || len(saltText) != base64.RawStdEncoding.EncodedLen(argonSaltBytes) ||
		len(hashText) != base64.RawStdEncoding.EncodedLen(argonHashBytes) {
		return false, errors.New("invalid or unsupported password hash")
	}
	salt, err := base64.RawStdEncoding.Strict().DecodeString(saltText)
	if err != nil {
		return false, errors.New("invalid password salt")
	}
	expected, err := base64.RawStdEncoding.Strict().DecodeString(hashText)
	if err != nil {
		return false, errors.New("invalid password digest")
	}
	digest := argon2.IDKey(password, salt, argonPasses, argonMemoryKiB, argonParallelism, argonHashBytes)
	return subtle.ConstantTimeCompare(digest, expected) == 1, nil
}
