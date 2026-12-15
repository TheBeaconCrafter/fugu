package beaconlabs

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"strings"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"golang.org/x/crypto/hkdf"
)

const sealPrefix = "fugu-aesgcm-v1:"

var errNoKey = errors.New("panel.token is not set; cannot derive the secret key")

// SecretKey derives the AES-256 key that protects stored secrets from the
// panel's token seed (config "panel.token"), with a purpose-specific HKDF
// label. If the seed changes, stored secrets must be entered again.
func SecretKey() ([]byte, error) {
	seed := config.PrivateKey.Value()
	if seed == "" {
		// the token service generates and persists the seed on first use
		if _, err := services.NewTokenService(); err != nil {
			return nil, err
		}
		seed = config.PrivateKey.Value()
	}
	if seed == "" {
		return nil, errNoKey
	}
	return DeriveKey([]byte(seed), "fugu-beaconlabs-db-password")
}

// DeriveKey derives a 32 byte key from secret material for one purpose.
func DeriveKey(material []byte, purpose string) ([]byte, error) {
	key := make([]byte, 32)
	if _, err := io.ReadFull(hkdf.New(sha256.New, material, nil, []byte(purpose)), key); err != nil {
		return nil, err
	}
	return key, nil
}

// Seal encrypts plaintext with AES-256-GCM. Empty input stays empty.
func Seal(key []byte, plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	out := gcm.Seal(nonce, nonce, []byte(plaintext), []byte(sealPrefix))
	return sealPrefix + base64.StdEncoding.EncodeToString(out), nil
}

// Open decrypts a value produced by Seal.
func Open(key []byte, sealed string) (string, error) {
	if sealed == "" {
		return "", nil
	}
	if !strings.HasPrefix(sealed, sealPrefix) {
		return "", errors.New("stored secret has an unknown format")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(sealed, sealPrefix))
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("stored secret is truncated")
	}
	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], []byte(sealPrefix))
	if err != nil {
		return "", errors.New("cannot decrypt stored secret (was panel.token changed?)")
	}
	return string(plain), nil
}
