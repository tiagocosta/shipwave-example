package mocks

import (
	"github.com/stretchr/testify/mock"
	"github.com/tiagocosta/shipwave-example/internal/domain"
)

var _ domain.TokenGenerator = (*TokenGeneratorMock)(nil)

type TokenGeneratorMock struct {
	mock.Mock
}

func (m *TokenGeneratorMock) Generate() (raw string, hash string, err error) {
	args := m.Called()
	return args.String(0), args.String(1), args.Error(2)
}

func (m *TokenGeneratorMock) Hash(rawToken string) string {
	args := m.Called(rawToken)
	return args.String(0)
}
