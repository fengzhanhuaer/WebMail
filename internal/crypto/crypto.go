package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// Vault handles credential encryption, password hashing, and session signing.
type Vault struct {
	aesKey  []byte
	hmacKey []byte
}

// NewVault derives separate AES-256 and HMAC-SHA256 keys from the master key.
func NewVault(masterKey string) *Vault {
	aesSum := sha256.Sum256([]byte("webmail:aes:" + masterKey))
	hmacSum := sha256.Sum256([]byte("webmail:hmac:" + masterKey))
	return &Vault{
		aesKey:  aesSum[:],
		hmacKey: hmacSum[:],
	}
}

// Encrypt encrypts plaintext using AES-256-GCM and returns a base64 string.
func (v *Vault) Encrypt(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	block, err := aes.NewCipher(v.aesKey)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ciphertext := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

// Decrypt decrypts a base64 AES-256-GCM payload back to plaintext.
func (v *Vault) Decrypt(encoded string) (string, error) {
	if encoded == "" {
		return "", nil
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("decode ciphertext: %w", err)
	}
	block, err := aes.NewCipher(v.aesKey)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("ciphertext too short")
	}
	nonce, data := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, data, nil)
	if err != nil {
		return "", fmt.Errorf("decrypt: %w", err)
	}
	return string(plain), nil
}

// HashPassword hashes the single-user master password with bcrypt.
func HashPassword(password string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(b), err
}

// VerifyPassword compares a plaintext password against a bcrypt hash.
func VerifyPassword(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// SignSession creates a signed session token valid for ttl.
// Format: "v1.<expiresUnix>.<nonce>.<hexHmac>"
func (v *Vault) SignSession(ttl time.Duration) (string, error) {
	nonceBuf := make([]byte, 16)
	if _, err := rand.Read(nonceBuf); err != nil {
		return "", err
	}
	exp := time.Now().Add(ttl).Unix()
	payload := fmt.Sprintf("v1.%d.%s", exp, hex.EncodeToString(nonceBuf))
	sig := v.sign(payload)
	return payload + "." + sig, nil
}

// VerifySession validates signature and expiry of a session token.
func (v *Vault) VerifySession(token string) bool {
	parts := strings.Split(token, ".")
	if len(parts) != 4 || parts[0] != "v1" {
		return false
	}
	payload := strings.Join(parts[:3], ".")
	expected := v.sign(payload)
	if !hmac.Equal([]byte(parts[3]), []byte(expected)) {
		return false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return false
	}
	return time.Now().Unix() < exp
}

// SignResource creates a time-limited HMAC token bound to a specific resource key
// (e.g. "rimg:<sha256>") so strictly sandboxed iframes (opaque origin, no cookies)
// can safely load locally cached images.
// Format: "r1.<expiresUnix>.<hexHmac>"
func (v *Vault) SignResource(resource string, ttl time.Duration) string {
	exp := time.Now().Add(ttl).Unix()
	payload := fmt.Sprintf("r1.%d.%s", exp, resource)
	sig := v.sign(payload)
	return fmt.Sprintf("r1.%d.%s", exp, sig)
}

// VerifyResource verifies a resource token produced by SignResource.
func (v *Vault) VerifyResource(resource, token string) bool {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != "r1" {
		return false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().Unix() >= exp {
		return false
	}
	payload := fmt.Sprintf("r1.%d.%s", exp, resource)
	expected := v.sign(payload)
	return hmac.Equal([]byte(parts[2]), []byte(expected))
}

func (v *Vault) sign(payload string) string {
	mac := hmac.New(sha256.New, v.hmacKey)
	mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}
