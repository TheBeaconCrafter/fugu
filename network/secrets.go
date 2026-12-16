package network

import (
	"errors"
	"regexp"
	"sort"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"gorm.io/gorm"
)

// Secrets for config templates ({{ secret "name" }}), stored AES-GCM encrypted with the panel's backup secret
// key (panel.backups.secretKey, see services/backupsecret.go). Values are never returned by the API.

// ErrSecretNotFound is returned for an unknown secret.
var ErrSecretNotFound = pufferpanel.CreateError("secret not found", "ErrNetworkSecretNotFound")

// MaxSecretSize caps a secret value.
const MaxSecretSize = 16 * 1024

var secretNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$`)

// SecretView is a secret without its value.
type SecretView struct {
	Name      string    `json:"name"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// ValidSecretName reports whether name can name a secret.
func ValidSecretName(name string) bool {
	return secretNamePattern.MatchString(name)
}

// ListSecrets lists the secret names, sorted.
func ListSecrets(db *gorm.DB) ([]SecretView, error) {
	var rows []models.NetworkSecret
	if err := db.Select("name", "updated_at").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]SecretView, len(rows))
	for i, r := range rows {
		out[i] = SecretView{Name: r.Name, UpdatedAt: r.UpdatedAt}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// PutSecret creates or replaces a secret.
func PutSecret(db *gorm.DB, name, value string) error {
	if !ValidSecretName(name) {
		return Invalid("secret names use letters, digits, '.', '_' and '-' (at most 100)")
	}
	if value == "" {
		return Invalid("the secret value is empty")
	}
	if len(value) > MaxSecretSize {
		return Invalid("the secret value is larger than %d bytes", MaxSecretSize)
	}
	enc, err := services.EncryptBackupSecret(value)
	if err != nil {
		return err
	}
	return db.Save(&models.NetworkSecret{Name: name, EncryptedValue: enc}).Error
}

// DeleteSecret removes a secret.
func DeleteSecret(db *gorm.DB, name string) error {
	res := db.Delete(&models.NetworkSecret{}, "name = ?", name)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrSecretNotFound
	}
	return nil
}

// GetSecret returns the decrypted value of a secret.
func GetSecret(db *gorm.DB, name string) (string, error) {
	var row models.NetworkSecret
	if err := db.Where("name = ?", name).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", ErrSecretNotFound
		}
		return "", err
	}
	return services.DecryptBackupSecret(row.EncryptedValue)
}

// SecretSource resolves secrets for templates.
type SecretSource func(name string) (string, error)

// DBSecrets resolves secrets from the database.
func DBSecrets(db *gorm.DB) SecretSource {
	return func(name string) (string, error) {
		return GetSecret(db, name)
	}
}
