package gormrepo

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/framework/models"
	"gorm.io/gorm"
)

type tokenRepo struct {
	db *gorm.DB
}

func NewTokenRepository(db *gorm.DB) domain.TokenRepository {
	return &tokenRepo{db: db}
}

func (r *tokenRepo) Create(ctx context.Context, token *domain.Token) error {
	record := models.TokenModelFromDomain(token)
	if err := conn(ctx, r.db).Create(record).Error; err != nil {
		return err
	}

	record.TokenModelUpdateDomain(token)

	return nil
}

func (r *tokenRepo) FindByID(ctx context.Context, id uint) (*domain.Token, error) {
	var record models.TokenModel
	if err := conn(ctx, r.db).Find(&record, id).Error; err != nil {
		return nil, err
	}

	if record.ID == 0 {
		return nil, domain.ErrTokenNotFound
	}

	token := record.TokenModelToDomain()

	return token, nil
}

func (r *tokenRepo) FindByHash(ctx context.Context, tokenHash string) (*domain.Token, error) {
	var record models.TokenModel
	result := conn(ctx, r.db).Where("token_hash = ?", tokenHash).Limit(1).Find(&record)
	if result.Error != nil {
		return nil, result.Error
	}

	if result.RowsAffected == 0 {
		return nil, domain.ErrTokenNotFound
	}

	token := record.TokenModelToDomain()

	return token, nil
}

func (r *tokenRepo) FindByHashAndPurpose(ctx context.Context, tokenHash string, purpose domain.TokenPurpose) (*domain.Token, error) {
	var record models.TokenModel
	result := conn(ctx, r.db).
		Where("token_hash = ? AND purpose = ?", tokenHash, purpose).
		Limit(1).
		Find(&record)
	if result.Error != nil {
		return nil, result.Error
	}

	if result.RowsAffected == 0 {
		return nil, domain.ErrTokenNotFound
	}

	token := record.TokenModelToDomain()

	return token, nil
}

func (r *tokenRepo) FindActiveSessionsByUserID(ctx context.Context, userID uint) ([]*domain.Token, error) {
	var records []models.TokenModel
	err := conn(ctx, r.db).
		Where("user_id = ? AND purpose = ? AND revoked_at IS NULL AND expires_at > ?",
			userID,
			domain.TokenPurposeRefresh,
			time.Now(),
		).
		Order("last_used_at DESC, created_at DESC").
		Find(&records).
		Error
	if err != nil {
		return nil, err
	}

	sessions := make([]*domain.Token, 0, len(records))
	for _, record := range records {
		sessions = append(sessions, record.TokenModelToDomain())
	}

	return sessions, nil
}

func (r *tokenRepo) Update(ctx context.Context, token *domain.Token) error {
	record := models.TokenModelFromDomain(token)
	if err := conn(ctx, r.db).
		Model(&models.TokenModel{}).
		Where("id = ?", record.ID).
		Updates(map[string]any{
			"last_used_at": record.LastUsedAt,
			"expires_at":   record.ExpiresAt,
			"revoked_at":   record.RevokedAt,
		}).Error; err != nil {
		return err
	}

	record.TokenModelUpdateDomain(token)

	return nil
}

func (r *tokenRepo) RevokeBySessionID(ctx context.Context, userID uint, sessionID uuid.UUID) error {
	now := time.Now()
	result := conn(ctx, r.db).
		Model(&models.TokenModel{}).
		Where("user_id = ? AND session_id = ? AND revoked_at IS NULL", userID, sessionID).
		Update("revoked_at", now)

	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return domain.ErrTokenNotFound
	}

	return nil
}

func (r *tokenRepo) RevokeAllByUserIDAndPurpose(ctx context.Context, userID uint, purpose domain.TokenPurpose) error {
	now := time.Now()
	return conn(ctx, r.db).
		Model(&models.TokenModel{}).
		Where("user_id = ? AND purpose = ? AND revoked_at IS NULL", userID, purpose).
		Update("revoked_at", now).Error
}

func (r *tokenRepo) RevokeOtherSessions(ctx context.Context, userID uint, exceptSessionID uuid.UUID) error {
	now := time.Now()
	return conn(ctx, r.db).
		Model(&models.TokenModel{}).
		Where("user_id = ? AND session_id IS NOT NULL AND session_id != ? AND revoked_at IS NULL",
			userID, exceptSessionID).
		Update("revoked_at", now).Error
}

// DeleteExpiredBefore deletes at most limit of the tokens expired or revoked
// before cutoff, and returns how many: a batch of the cleanup (see
// database.DeleteInBatches). The derived table lets MySQL and MariaDB, which
// take no LIMIT in a subquery of IN, run it as PostgreSQL does.
func (r *tokenRepo) DeleteExpiredBefore(ctx context.Context, cutoff time.Time, limit int) (int64, error) {
	db := conn(ctx, r.db)
	batch := db.Model(&models.TokenModel{}).Select("id").
		Where("expires_at < ?", cutoff).
		Or("revoked_at IS NOT NULL AND revoked_at < ?", cutoff).
		Limit(limit)
	result := db.Where("id IN (?)", db.Table("(?) AS batch", batch).Select("id")).
		Delete(&models.TokenModel{})

	return result.RowsAffected, result.Error
}
