package domain_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/mocks"
)

type userTestSuite struct {
	suite.Suite
	passwordHasher domain.PasswordHasher
}

func TestUserTestSuite(t *testing.T) {
	suite.Run(t, new(userTestSuite))
}

func (suite *userTestSuite) SetupSuite() {
	passwordHasher := new(mocks.PasswordHasherMock)
	passwordHasher.On("Hash", mock.Anything).Return("hashed_password", nil)
	passwordHasher.On("Compare", mock.Anything, mock.Anything).Return(nil)
	suite.passwordHasher = passwordHasher
}

func (suite *userTestSuite) Test_GivenValidParams_WhenCreateUser_ThenReturnUser() {
	expectedFirstName := "Tiago"
	expectedLastName := "Silva"
	expectedEmail := "test@test.com"
	expectedIsActive := false
	rawPassword := "Pass#123"
	expectedPasswordHash, _ := suite.passwordHasher.Hash(rawPassword)

	actualUser, err := domain.NewUser(expectedFirstName, expectedLastName, expectedEmail, rawPassword, suite.passwordHasher)

	suite.Nil(err)
	suite.NotNil(actualUser)
	suite.Equal(expectedFirstName, actualUser.FirstName)
	suite.Equal(expectedLastName, actualUser.LastName)
	suite.Equal(expectedEmail, actualUser.Email)
	suite.Equal(expectedPasswordHash, actualUser.Password)
	suite.False(expectedIsActive)
}

func (suite *userTestSuite) Test_GivenEmptyFirstName_WhenCreateUser_ThenReturnError() {
	firstName := "  "
	lastName := "Silva"
	email := "test@test.com"
	rawPassword := "Pass#123"

	expectedErrorMessage := "first name should not be empty"

	actualUser, err := domain.NewUser(firstName, lastName, email, rawPassword, suite.passwordHasher)

	suite.Nil(actualUser)
	suite.NotNil(err)
	suite.Equal(expectedErrorMessage, err.Error())
}

func (suite *userTestSuite) Test_GivenEmptyLastName_WhenCreateUser_ThenReturnError() {
	firstName := "Tiago"
	lastName := "  "
	email := "test@test.com"
	rawPassword := "Pass#123"

	expectedErrorMessage := "last name should not be empty"

	actualUser, err := domain.NewUser(firstName, lastName, email, rawPassword, suite.passwordHasher)

	suite.Nil(actualUser)
	suite.NotNil(err)
	suite.Equal(expectedErrorMessage, err.Error())
}

func (suite *userTestSuite) Test_GivenEmptyEmail_WhenCreateUser_ThenReturnError() {
	firstName := "Tiago"
	lastName := "Silva"
	email := "  "
	rawPassword := "Pass#123"

	expectedErrorMessage := "email should not be empty"

	actualUser, err := domain.NewUser(firstName, lastName, email, rawPassword, suite.passwordHasher)

	suite.Nil(actualUser)
	suite.NotNil(err)
	suite.Equal(expectedErrorMessage, err.Error())
}

func (suite *userTestSuite) Test_GivenPasswordLengthLessThan8_WhenCreateUser_ThenReturnError() {
	firstName := "Tiago"
	lastName := "Silva"
	email := "test@test.com"
	rawPassword := "Pass#12"

	expectedErrorMessage := "password must be at least 8 characters long"

	actualUser, err := domain.NewUser(firstName, lastName, email, rawPassword, suite.passwordHasher)

	suite.Nil(actualUser)
	suite.NotNil(err)
	suite.Equal(expectedErrorMessage, err.Error())
}

func (suite *userTestSuite) Test_GivenPasswordWithNoNumber_WhenCreateUser_ThenReturnError() {
	firstName := "Tiago"
	lastName := "Silva"
	email := "test@test.com"
	rawPassword := "Password"

	expectedErrorMessage := "password must contain at least one number"

	actualUser, err := domain.NewUser(firstName, lastName, email, rawPassword, suite.passwordHasher)

	suite.Nil(actualUser)
	suite.NotNil(err)
	suite.Equal(expectedErrorMessage, err.Error())
}

func (suite *userTestSuite) Test_GivenPasswordWithNoUpperCaseLetter_WhenCreateUser_ThenReturnError() {
	firstName := "Tiago"
	lastName := "Silva"
	email := "test@test.com"
	rawPassword := "pass123#"

	expectedErrorMessage := "password must contain at least one uppercase letter"

	actualUser, err := domain.NewUser(firstName, lastName, email, rawPassword, suite.passwordHasher)

	suite.Nil(actualUser)
	suite.NotNil(err)
	suite.Equal(expectedErrorMessage, err.Error())
}

func (suite *userTestSuite) Test_GivenPasswordWithNoSpecialCharacter_WhenCreateUser_ThenReturnError() {
	firstName := "Tiago"
	lastName := "Silva"
	email := "test@test.com"
	rawPassword := "Pass1234"

	expectedErrorMessage := "password must contain at least one special character"

	actualUser, err := domain.NewUser(firstName, lastName, email, rawPassword, suite.passwordHasher)

	suite.Nil(actualUser)
	suite.NotNil(err)
	suite.Equal(expectedErrorMessage, err.Error())
}

func (suite *userTestSuite) Test_GivenValidParams_WhenUpdateUser_ThenReturnUpdatedUser() {
	expectedFirstName := "Tiago"
	expectedLastName := "Silva"
	email := "test@test.com"
	rawPassword := "Pass#123"
	expectedPasswordHash, _ := suite.passwordHasher.Hash(rawPassword)
	expectedUpdatedAt := time.Now()

	user, _ := domain.NewUser("Mateus", "Mateus", email, rawPassword, suite.passwordHasher)
	user.Update(expectedFirstName, expectedLastName)

	suite.Equal(expectedFirstName, user.FirstName)
	suite.Equal(expectedLastName, user.LastName)
	suite.Equal(email, user.Email)
	suite.Equal(expectedPasswordHash, user.Password)
	suite.LessOrEqual(expectedUpdatedAt, user.UpdatedAt)
	suite.False(user.IsActive())
}

func (suite *userTestSuite) Test_GivenInactiveUser_WhenActivateUser_ThenReturnActivatedUser() {
	firstName := "Tiago"
	lastName := "Silva"
	email := "test@test.com"
	rawPassword := "Pass#123"

	user, _ := domain.NewUser(firstName, lastName, email, rawPassword, suite.passwordHasher)
	suite.NotNil(user)
	suite.False(user.IsActive())

	err := user.Activate()
	suite.Nil(err)
	suite.True(user.IsActive())
}

func (suite *userTestSuite) Test_GivenActiveUser_WhenActivateUser_ThenReturnError() {
	firstName := "Tiago"
	lastName := "Silva"
	email := "test@test.com"
	rawPassword := "Pass#123"

	expectedErrorMessage := "user account is already active"

	user, _ := domain.NewUser(firstName, lastName, email, rawPassword, suite.passwordHasher)
	suite.NotNil(user)
	suite.False(user.IsActive())

	err := user.Activate()
	suite.Nil(err)
	suite.True(user.IsActive())

	err = user.Activate()
	suite.NotNil(err)
	suite.Equal(expectedErrorMessage, err.Error())
}

func (suite *userTestSuite) Test_GivenMixedCaseEmailWithSpaces_WhenCreateUser_ThenStoreNormalizedEmail() {
	actualUser, err := domain.NewUser("Tiago", "Silva", "  Test.User@Example.COM ", "Pass#123", suite.passwordHasher)

	suite.Nil(err)
	suite.Equal("test.user@example.com", actualUser.Email)
}

func (suite *userTestSuite) Test_GivenEmails_WhenNormalizeEmail_ThenReturnTrimmedLowercase() {
	cases := map[string]string{
		"test@test.com":          "test@test.com",
		"Test@Test.com":          "test@test.com",
		"  test@test.com\t\n":    "test@test.com",
		" MiXeD.Case@Domain.IO ": "mixed.case@domain.io",
		"":                       "",
	}

	for input, expected := range cases {
		suite.Equal(expected, domain.NormalizeEmail(input), "input %q", input)
	}
}

func (suite *userTestSuite) Test_GivenEmails_WhenCreateUser_ThenAcceptOnlyBareAddresses() {
	valid := []string{
		"john@example.com",
		"john.doe+tag@sub.example.co",
		"JOHN@EXAMPLE.COM",
	}
	invalid := []string{
		"john",
		"john@",
		"@example.com",
		"john@localhost",
		"john@example.",
		"john@.example.com",
		"john doe@example.com",
		"John <john@example.com>",
		"john@example.com, jane@example.com",
	}

	for _, email := range valid {
		_, err := domain.NewUser("Tiago", "Silva", email, "Pass#123", suite.passwordHasher)
		suite.Nil(err, "%q should be accepted", email)
	}
	for _, email := range invalid {
		_, err := domain.NewUser("Tiago", "Silva", email, "Pass#123", suite.passwordHasher)
		suite.ErrorIs(err, domain.ErrEmailInvalid, "%q should be refused", email)
	}
}
