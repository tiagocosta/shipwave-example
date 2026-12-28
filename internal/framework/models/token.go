package models

import (
	"time"

	"github.com/google/uuid"
	"github.com/tiagocosta/shipwave-example/internal/domain"
)

type TokenModel struct {
	ID         uint       `gorm:"primaryKey"`
	SessionID  *uuid.UUID `gorm:"type:uuid;index"`
	ParentID   *uint      `gorm:"index"`
	UserID     uint       `gorm:"not null;index"`
	Purpose    string     `gorm:"type:varchar(30);not null;index"`
	TokenHash  string     `gorm:"type:varchar(64);uniqueIndex;not null"`
	UserAgent  string     `gorm:"type:text;not null;default:''"`
	IPAddress  string     `gorm:"type:varchar(45);not null;default:''"`
	LastUsedAt *time.Time
	ExpiresAt  time.Time `gorm:"not null;index"`
	RevokedAt  *time.Time
	CreatedAt  time.Time `gorm:"not null"`
}

func (TokenModel) TableName() string {
	return "tokens"
}

func TokenModelFromDomain(token *domain.Token) *TokenModel {
	var sessionID *uuid.UUID
	if token.SessionID != nil {
		sessionID = token.SessionID
	}
	var parentID *uint
	if token.ParentID != nil && *token.ParentID > 0 {
		parentID = token.ParentID
	}

	return &TokenModel{
		ID:         token.ID,
		SessionID:  sessionID,
		ParentID:   parentID,
		UserID:     token.UserID,
		Purpose:    string(token.Purpose),
		TokenHash:  token.TokenHash,
		UserAgent:  token.UserAgent,
		IPAddress:  token.IPAddress,
		LastUsedAt: token.LastUsedAt,
		ExpiresAt:  token.ExpiresAt,
		RevokedAt:  token.RevokedAt,
		CreatedAt:  token.CreatedAt,
	}
}

func (m *TokenModel) TokenModelToDomain() *domain.Token {
	return &domain.Token{
		ID:         m.ID,
		SessionID:  m.SessionID,
		ParentID:   m.ParentID,
		UserID:     m.UserID,
		Purpose:    domain.TokenPurpose(m.Purpose),
		TokenHash:  m.TokenHash,
		UserAgent:  m.UserAgent,
		IPAddress:  m.IPAddress,
		LastUsedAt: m.LastUsedAt,
		ExpiresAt:  m.ExpiresAt,
		RevokedAt:  m.RevokedAt,
		CreatedAt:  m.CreatedAt,
	}
}

func (m *TokenModel) TokenModelUpdateDomain(token *domain.Token) {
	token.ID = m.ID
	token.SessionID = m.SessionID
	token.ParentID = m.ParentID
	token.UserID = m.UserID
	token.Purpose = domain.TokenPurpose(m.Purpose)
	token.TokenHash = m.TokenHash
	token.UserAgent = m.UserAgent
	token.IPAddress = m.IPAddress
	token.LastUsedAt = m.LastUsedAt
	token.ExpiresAt = m.ExpiresAt
	token.RevokedAt = m.RevokedAt
	token.CreatedAt = m.CreatedAt
}
