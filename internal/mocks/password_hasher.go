package mocks

import (
	"github.com/stretchr/testify/mock"
	"github.com/tiagocosta/shipwave-example/internal/domain"
)

var _ domain.PasswordHasher = (*PasswordHasherMock)(nil)

type PasswordHasherMock struct {
	mock.Mock
}

func (m *PasswordHasherMock) Hash(password string) (string, error) {
	args := m.Called(password)
	return args.String(0), args.Error(1)
}

func (m *PasswordHasherMock) Compare(hashedPassword, password string) error {
	args := m.Called(hashedPassword, password)
	return args.Error(0)
}

func (m *PasswordHasherMock) CompareUnknown(password string) error {
	args := m.Called(password)
	return args.Error(0)
}
