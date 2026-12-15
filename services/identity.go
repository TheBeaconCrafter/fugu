package services

import (
	"errors"
	"strings"

	"github.com/pufferpanel/pufferpanel/v3/identity"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// GetBySlug finds a server by its slug. The slug is normalized first; an
// invalid slug simply finds nothing.
func (ss *Server) GetBySlug(slug string) (*models.Server, error) {
	slug = identity.NormalizeSlug(slug)
	if identity.ValidateSlug(slug) != nil {
		return nil, gorm.ErrRecordNotFound
	}
	model := &models.Server{}
	err := ss.DB.Preload(clause.Associations).Where("slug = ?", slug).First(model).Error
	if err != nil {
		return nil, err
	}
	return model, nil
}

// SetSlug validates and stores the slug of a server. An empty slug removes
// it. Slugs must be unique and may not equal the identifier of any server.
func (ss *Server) SetSlug(server *models.Server, slug string) error {
	slug = identity.NormalizeSlug(slug)
	if slug == "" {
		server.Slug = nil
		return ss.DB.Model(&models.Server{}).Where("identifier = ?", server.Identifier).UpdateColumn("slug", nil).Error
	}
	if err := identity.ValidateSlug(slug); err != nil {
		return err
	}
	if server.Slug != nil && *server.Slug == slug {
		return nil
	}

	var count int64
	err := ss.DB.Model(&models.Server{}).
		Where("identifier <> ? AND (slug = ? OR LOWER(identifier) = ?)", server.Identifier, slug, slug).
		Count(&count).Error
	if err != nil {
		return err
	}
	if count > 0 {
		return identity.ErrSlugTaken
	}

	err = ss.DB.Model(&models.Server{}).Where("identifier = ?", server.Identifier).UpdateColumn("slug", slug).Error
	if err != nil {
		if isUniqueViolation(err) {
			return identity.ErrSlugTaken
		}
		return err
	}
	server.Slug = &slug
	return nil
}

// SetImage stores the file name of a custom image (empty for the default).
func (ss *Server) SetImage(server *models.Server, kind identity.ImageKind, storedName string) error {
	column := "banner_image"
	if kind == identity.ImageIcon {
		column = "icon_image"
	}
	err := ss.DB.Model(&models.Server{}).Where("identifier = ?", server.Identifier).UpdateColumn(column, storedName).Error
	if err != nil {
		return err
	}
	if kind == identity.ImageIcon {
		server.IconImage = storedName
	} else {
		server.BannerImage = storedName
	}
	return nil
}

func isUniqueViolation(err error) bool {
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate")
}
