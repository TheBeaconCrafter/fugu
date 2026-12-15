package services

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"sync"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/logging"
)

// Fugu: backup target secrets (WebDAV passwords, ...) are stored AES-256-GCM encrypted with
// panel.backups.secretKey, so a leaked database dump alone does not reveal them.

const backupSecretPrefix = "v1:"

// ErrBackupSecretUndecryptable is returned when a stored secret cannot be decrypted (e.g. the
// secret key in config.json was changed).
var ErrBackupSecretUndecryptable = errors.New("stored backup target secret cannot be decrypted, set the password again")

var backupKeyLock sync.Mutex

// EnsureBackupSecretKey generates panel.backups.secretKey if it is not set. With save the key is
// written to config.json.
func EnsureBackupSecretKey(save bool) error {
	backupKeyLock.Lock()
	defer backupKeyLock.Unlock()
	if config.BackupSecretKey.Value() != "" {
		return nil
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return err
	}
	return config.BackupSecretKey.Set(hex.EncodeToString(k), save)
}

func backupSecretKey() ([]byte, error) {
	if config.BackupSecretKey.Value() == "" {
		// normally generated at startup; keep working (in memory) if config.json is not writable
		if err := EnsureBackupSecretKey(true); err != nil {
			logging.Error.Printf("could not save panel.backups.secretKey: %s", err)
			if config.BackupSecretKey.Value() == "" {
				return nil, err
			}
		}
	}
	raw := strings.TrimSpace(config.BackupSecretKey.Value())
	if k, err := hex.DecodeString(raw); err == nil && len(k) == 32 {
		return k, nil
	}
	// any other value is treated as a passphrase
	sum := sha256.Sum256([]byte(raw))
	return sum[:], nil
}

// EncryptBackupSecret encrypts a target secret. The empty string stays empty.
func EncryptBackupSecret(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	key, err := backupSecretKey()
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
	nonce := make([]byte, gcm.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plain), []byte("fugu-backup-target"))
	return backupSecretPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

// DecryptBackupSecret reverses EncryptBackupSecret.
func DecryptBackupSecret(enc string) (string, error) {
	if enc == "" {
		return "", nil
	}
	if !strings.HasPrefix(enc, backupSecretPrefix) {
		return "", ErrBackupSecretUndecryptable
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(enc, backupSecretPrefix))
	if err != nil {
		return "", ErrBackupSecretUndecryptable
	}
	key, err := backupSecretKey()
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
	if len(data) < gcm.NonceSize() {
		return "", ErrBackupSecretUndecryptable
	}
	plain, err := gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], []byte("fugu-backup-target"))
	if err != nil {
		return "", ErrBackupSecretUndecryptable
	}
	return string(plain), nil
}
