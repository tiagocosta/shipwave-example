package gormrepo

import (
	"context"

	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/framework/models"
	"gorm.io/gorm"
)

type adminActionRepo struct {
	db *gorm.DB
}

func NewAdminActionRepository(db *gorm.DB) domain.AdminActionRepository {
	return &adminActionRepo{db: db}
}

func (r *adminActionRepo) Create(ctx context.Context, action *domain.AdminAction) error {
	record, err := models.AdminActionModelFromDomain(action)
	if err != nil {
		return err
	}
	if err := conn(ctx, r.db).Create(record).Error; err != nil {
		return err
	}
	action.ID = record.ID
	return nil
}

func (r *adminActionRepo) FindAll(ctx context.Context, filter domain.AdminActionFilter, params domain.PaginationParams) (*domain.PaginatedResult[domain.AdminAction], error) {
	query := conn(ctx, r.db).Model(&models.AdminActionModel{})
	if filter.ActorID != 0 {
		query = query.Where("actor_id = ?", filter.ActorID)
	}
	if filter.TargetID != 0 {
		query = query.Where("target_id = ?", filter.TargetID)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, err
	}

	var records []models.AdminActionModel
	offset := (params.Page - 1) * params.PageSize
	if err := query.Order("id DESC").Limit(params.PageSize).Offset(offset).Find(&records).Error; err != nil {
		return nil, err
	}

	items := make([]domain.AdminAction, 0, len(records))
	for _, record := range records {
		action, err := record.AdminActionModelToDomain()
		if err != nil {
			return nil, err
		}
		items = append(items, *action)
	}

	return &domain.PaginatedResult[domain.AdminAction]{
		Items:      items,
		TotalItems: total,
		Page:       params.Page,
		PageSize:   params.PageSize,
		TotalPages: int((total + int64(params.PageSize) - 1) / int64(params.PageSize)),
	}, nil
}
