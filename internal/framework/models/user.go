package models

import (
	"time"

	"github.com/tiagocosta/shipwave-example/internal/domain"
)

type UserModel struct {
	ID        uint   `gorm:"primaryKey"`
	FirstName string `gorm:"not null"`
	LastName  string `gorm:"not null"`
	Email     string `gorm:"uniqueIndex;not null"`
	Active    bool   `gorm:"column:user_active;not null"`
	Password  string `gorm:"not null"`
	BlockedAt *time.Time
	CreatedAt time.Time `gorm:"not null"`
	UpdatedAt time.Time `gorm:"not null"`
}

func (UserModel) TableName() string {
	return "users"
}

func UserModelFromDomain(user *domain.User) *UserModel {
	return &UserModel{
		ID:        user.ID,
		FirstName: user.FirstName,
		LastName:  user.LastName,
		Email:     user.Email,
		Active:    user.Active,
		Password:  user.Password,
		BlockedAt: user.BlockedAt,
		CreatedAt: user.CreatedAt,
		UpdatedAt: user.UpdatedAt,
	}
}

func (m *UserModel) UserModelToDomain() *domain.User {
	return &domain.User{
		ID:        m.ID,
		FirstName: m.FirstName,
		LastName:  m.LastName,
		Email:     m.Email,
		Active:    m.Active,
		Password:  m.Password,
		BlockedAt: m.BlockedAt,
		CreatedAt: m.CreatedAt,
		UpdatedAt: m.UpdatedAt,
	}
}

func (m *UserModel) UserModelUpdateDomain(user *domain.User) {
	user.ID = m.ID
	user.FirstName = m.FirstName
	user.LastName = m.LastName
	user.Email = m.Email
	user.Active = m.Active
	user.Password = m.Password
	user.BlockedAt = m.BlockedAt
	user.CreatedAt = m.CreatedAt
	user.UpdatedAt = m.UpdatedAt
}

// UserRoleModel is a role of a user, a row of user_roles.
type UserRoleModel struct {
	UserID    uint        `gorm:"primaryKey;autoIncrement:false"`
	Role      domain.Role `gorm:"primaryKey;size:50"`
	CreatedAt time.Time   `gorm:"not null"`
}

func (UserRoleModel) TableName() string {
	return "user_roles"
}
