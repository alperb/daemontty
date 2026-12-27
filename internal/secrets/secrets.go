// Package secrets implements ADR 0004.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/crypto/bcrypt"
)

const (
	// Lets secret scanners recognise leaked deploy tokens.
	PREFIX_TOKEN = "dty_"

	LENGTH_TOKEN_BYTES = 32
	LENGTH_KEY_BYTES   = 32

	LENGTH_PASSWORD_MINIMUM = 12
	// bcrypt silently ignores everything past 72 bytes.
	LENGTH_PASSWORD_MAXIMUM = 72
	COST_BCRYPT             = 12

	VERSION_BOX        = 1
	LENGTH_BOX_VERSION = 1

	PERMISSION_DIR_KEY  = 0o700
	PERMISSION_FILE_KEY = 0o600
)

func NewToken(prefix string) (plain, hash string) {
	b := make([]byte, LENGTH_TOKEN_BYTES)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	plain = prefix + base64.RawURLEncoding.EncodeToString(b)
	return plain, HashToken(plain)
}

// A fast hash is enough: tokens carry 256 random bits, so there is nothing to
// brute-force, and looking up by hash avoids timing-sensitive comparisons.
func HashToken(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

func HashPassword(pw string) (string, error) {
	if len(pw) < LENGTH_PASSWORD_MINIMUM {
		return "", fmt.Errorf("password must be at least %d characters", LENGTH_PASSWORD_MINIMUM)
	}
	if len(pw) > LENGTH_PASSWORD_MAXIMUM {
		return "", fmt.Errorf("password must be at most %d bytes", LENGTH_PASSWORD_MAXIMUM)
	}
	h, err := bcrypt.GenerateFromPassword([]byte(pw), COST_BCRYPT)
	return string(h), err
}

func CheckPassword(hash, pw string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}

// Ciphertext layout: version byte || nonce || sealed.
type Box struct {
	aead cipher.AEAD
}

func NewBox(key []byte) (*Box, error) {
	if len(key) != LENGTH_KEY_BYTES {
		return nil, fmt.Errorf("encryption key must be %d bytes, got %d", LENGTH_KEY_BYTES, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

func LoadOrCreateKey(path string) ([]byte, error) {
	key, err := os.ReadFile(path)
	if err == nil {
		if len(key) != LENGTH_KEY_BYTES {
			return nil, fmt.Errorf("%s: expected %d bytes, found %d", path, LENGTH_KEY_BYTES, len(key))
		}
		return key, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	key = make([]byte, LENGTH_KEY_BYTES)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), PERMISSION_DIR_KEY); err != nil {
		return nil, err
	}
	// O_EXCL: never clobber a key another process created concurrently.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, PERMISSION_FILE_KEY)
	if err != nil {
		return nil, err
	}
	if _, err := f.Write(key); err != nil {
		f.Close()
		return nil, err
	}
	return key, f.Close()
}

// aad names the slot a value belongs to (e.g. "env:<app>:<KEY>"), so a
// ciphertext copied into another row fails to open instead of leaking there.
func (b *Box) Seal(plaintext, aad []byte) []byte {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		panic(err)
	}
	out := make([]byte, 0, LENGTH_BOX_VERSION+len(nonce)+len(plaintext)+b.aead.Overhead())
	out = append(out, VERSION_BOX)
	out = append(out, nonce...)
	return b.aead.Seal(out, nonce, plaintext, aad)
}

func (b *Box) Open(ciphertext, aad []byte) ([]byte, error) {
	header := LENGTH_BOX_VERSION + b.aead.NonceSize()
	if len(ciphertext) < header || ciphertext[0] != VERSION_BOX {
		return nil, errors.New("malformed ciphertext")
	}
	return b.aead.Open(nil, ciphertext[LENGTH_BOX_VERSION:header], ciphertext[header:], aad)
}
