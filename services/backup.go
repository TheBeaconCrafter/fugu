package services

import (
	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Backup struct {
	DB *gorm.DB
}

func (bs *Backup) GetAllForServer(serverID string) ([]*models.Backup, error) {
	var records []*models.Backup
	err := bs.DB.Where(&models.Backup{ServerID: serverID}).Find(&records).Error
	return records, err
}

func (bs *Backup) Get(serverId string, id uint) (*models.Backup, error) {
	var record *models.Backup
	err := bs.DB.Where(&models.Backup{ServerID: serverId, ID: id}).First(&record).Error
	return record, err
}

func (bs *Backup) Create(model *models.Backup) error {
	return bs.DB.Create(model).Error
}

func (bs *Backup) Update(model *models.Backup) error {
	return bs.DB.Omit(clause.Associations).Save(model).Error
}

func (bs *Backup) Delete(id uint) error {
	return bs.DB.Delete(&models.Backup{
		ID: id,
	}).Error
}

// CountForServer returns how many backups the server has.
func (bs *Backup) CountForServer(serverID string) (int64, error) {
	var count int64
	err := bs.DB.Model(&models.Backup{}).Where("server_id = ?", serverID).Count(&count).Error
	return count, err
}
