package models

import (
	"encoding/json"
	"time"

	"github.com/tiagocosta/shipwave-example/internal/domain"
)

// AdminActionModel is a row of admin_actions, the audit trail of the admins.
// Details are JSON text, NULL for none.
type AdminActionModel struct {
	ID        uint                   `gorm:"primaryKey"`
	ActorID   uint                   `gorm:"not null"`
	Action    domain.AdminActionType `gorm:"size:50;not null"`
	TargetID  uint                   `gorm:"not null"`
	Details   *string
	CreatedAt time.Time `gorm:"not null"`
}

func (AdminActionModel) TableName() string {
	return "admin_actions"
}

func AdminActionModelFromDomain(action *domain.AdminAction) (*AdminActionModel, error) {
	record := &AdminActionModel{
		ID:        action.ID,
		ActorID:   action.ActorID,
		Action:    action.Action,
		TargetID:  action.TargetID,
		CreatedAt: action.CreatedAt,
	}
	if action.Details != nil {
		details, err := json.Marshal(action.Details)
		if err != nil {
			return nil, err
		}
		text := string(details)
		record.Details = &text
	}
	return record, nil
}

func (m *AdminActionModel) AdminActionModelToDomain() (*domain.AdminAction, error) {
	action := &domain.AdminAction{
		ID:        m.ID,
		ActorID:   m.ActorID,
		Action:    m.Action,
		TargetID:  m.TargetID,
		CreatedAt: m.CreatedAt,
	}
	if m.Details != nil {
		if err := json.Unmarshal([]byte(*m.Details), &action.Details); err != nil {
			return nil, err
		}
	}
	return action, nil
}
