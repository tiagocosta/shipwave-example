package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/framework/auth"
	"github.com/tiagocosta/shipwave-example/internal/mocks"
	"github.com/tiagocosta/shipwave-example/internal/usecase"
	"github.com/tiagocosta/shipwave/pkg/authcookie"
)

// userRolesResponseTestSuite checks the roles in the user of the responses,
// and that no request body changes them.
type userRolesResponseTestSuite struct {
	suite.Suite
}

func TestUserRolesResponseTestSuite(t *testing.T) {
	suite.Run(t, new(userRolesResponseTestSuite))
}

func (suite *userRolesResponseTestSuite) serve(handler http.HandlerFunc, user *domain.User, method, body string) *httptest.ResponseRecorder {
	ctx := auth.WithAuthentication(context.Background(), user, "access-token", nil)
	req := httptest.NewRequestWithContext(ctx, method, "/users/me", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

// roles reads data.roles of a response, failing when it is missing or null.
func (suite *userRolesResponseTestSuite) roles(rec *httptest.ResponseRecorder) []string {
	suite.Require().Equal(http.StatusOK, rec.Code, rec.Body.String())
	var response struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	suite.Require().NoError(json.Unmarshal(rec.Body.Bytes(), &response), rec.Body.String())
	raw, ok := response.Data["roles"]
	suite.Require().True(ok, "no roles in %s", rec.Body.String())
	var roles []string
	suite.Require().NoError(json.Unmarshal(raw, &roles))
	suite.Require().NotNil(roles, "roles is [], not null: %s", raw)
	return roles
}

func (suite *userRolesResponseTestSuite) Test_GivenAUserWithRoles_WhenMe_ThenItsRolesAreInTheResponse() {
	user := &domain.User{ID: 7, Active: true, Roles: []domain.Role{domain.RoleAdmin, "support"}}

	rec := suite.serve(NewAccountHandler(AccountUsecases{}, authcookie.RefreshToken{}).Me, user, http.MethodGet, "")

	suite.Equal([]string{"admin", "support"}, suite.roles(rec))
}

func (suite *userRolesResponseTestSuite) Test_GivenAUserWithoutRoles_WhenMe_ThenAnEmptyList() {
	rec := suite.serve(NewAccountHandler(AccountUsecases{}, authcookie.RefreshToken{}).Me, &domain.User{ID: 7, Active: true}, http.MethodGet, "")

	suite.Equal([]string{}, suite.roles(rec))
}

func (suite *userRolesResponseTestSuite) Test_GivenRolesInTheBody_WhenUpdateUser_ThenTheRolesDoNotChange() {
	stored := &domain.User{ID: 7, FirstName: "John", LastName: "Smith", Email: "john@example.com", Active: true}
	userRepo := new(mocks.UserRepositoryMock)
	userRepo.On("FindById", mock.Anything, uint(7)).Return(stored, nil).Once()
	userRepo.On("Update", mock.Anything, mock.MatchedBy(func(u *domain.User) bool {
		return u.FirstName == "Johnny" && len(u.Roles) == 0
	})).Return(nil).Once()
	handler := NewAccountHandler(AccountUsecases{Update: usecase.NewUpdateUserUsecase(userRepo)}, authcookie.RefreshToken{}).Update

	rec := suite.serve(handler, &domain.User{ID: 7, Active: true}, http.MethodPut,
		`{"first_name":"Johnny","last_name":"Smith","roles":["admin"]}`)

	suite.Equal([]string{}, suite.roles(rec))
	userRepo.AssertExpectations(suite.T())
	userRepo.AssertNotCalled(suite.T(), "GrantRole", mock.Anything, mock.Anything, mock.Anything)
}

const deleteAccountCookieName = "app_refresh_token"

// deleteAccountTestSuite drives DELETE /users/me through the real use case,
// with the repositories mocked.
type deleteAccountTestSuite struct {
	suite.Suite
	userRepo       *mocks.UserRepositoryMock
	tokenRepo      *mocks.TokenRepositoryMock
	passwordHasher *mocks.PasswordHasherMock
	handler        http.HandlerFunc
}

func TestDeleteAccountTestSuite(t *testing.T) {
	suite.Run(t, new(deleteAccountTestSuite))
}

func (suite *deleteAccountTestSuite) SetupTest() {
	suite.userRepo = new(mocks.UserRepositoryMock)
	suite.tokenRepo = new(mocks.TokenRepositoryMock)
	suite.passwordHasher = new(mocks.PasswordHasherMock)
	transactor := new(mocks.TransactorMock)
	transactor.On("WithinTransaction", mock.Anything).Return(nil)

	uc := usecase.NewDeleteAccountUsecase(transactor, suite.userRepo, suite.tokenRepo, suite.passwordHasher, domain.NoEvents)
	refreshCookie := authcookie.RefreshToken{
		Transport: authcookie.TransportCookie,
		Name:      deleteAccountCookieName,
		Path:      "/api/v1/auth",
	}

	suite.handler = NewAccountHandler(AccountUsecases{Delete: uc}, refreshCookie).Delete
}

func (suite *deleteAccountTestSuite) deleteMe(body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodDelete, "/users/me", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	// set by the auth middleware
	req = req.WithContext(auth.WithAuthentication(req.Context(), &domain.User{ID: 7, Active: true}, "access-token", nil))
	rec := httptest.NewRecorder()
	suite.handler(rec, req)
	return rec
}

func (suite *deleteAccountTestSuite) cookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == deleteAccountCookieName {
			return c
		}
	}
	return nil
}

func (suite *deleteAccountTestSuite) expectUser() {
	suite.userRepo.On("FindById", mock.Anything, uint(7)).Return(&domain.User{ID: 7, Password: "hash"}, nil).Once()
}

func (suite *deleteAccountTestSuite) Test_GivenRightPassword_WhenDeleteMe_ThenDeleteTheAuthenticatedUserAndClearTheCookie() {
	suite.expectUser()
	suite.passwordHasher.On("Compare", "hash", "Pass123#").Return(nil).Once()
	suite.tokenRepo.On("RevokeAllByUserIDAndPurpose", mock.Anything, uint(7), mock.Anything).Return(nil)
	suite.userRepo.On("Delete", mock.Anything, uint(7)).Return(nil).Once()

	rec := suite.deleteMe(`{"current_password":"Pass123#"}`)

	suite.Equal(http.StatusNoContent, rec.Code, rec.Body.String())
	suite.Empty(rec.Body.String())
	cookie := suite.cookie(rec)
	suite.Require().NotNil(cookie, "the refresh token cookie must be cleared")
	suite.Empty(cookie.Value)
	suite.Negative(cookie.MaxAge)
	suite.userRepo.AssertExpectations(suite.T())
}

func (suite *deleteAccountTestSuite) Test_GivenWrongPassword_WhenDeleteMe_ThenUnauthorizedAndNothingIsDeleted() {
	suite.expectUser()
	suite.passwordHasher.On("Compare", "hash", "Wrong123#").Return(errors.New("mismatch")).Once()

	rec := suite.deleteMe(`{"current_password":"Wrong123#"}`)

	suite.Equal(http.StatusUnauthorized, rec.Code)
	suite.Contains(rec.Body.String(), "WRONG_CURRENT_PASSWORD")
	suite.Nil(suite.cookie(rec), "a failed deletion must keep the session")
	suite.userRepo.AssertNotCalled(suite.T(), "Delete", mock.Anything, mock.Anything)
}

func (suite *deleteAccountTestSuite) Test_GivenNoPassword_WhenDeleteMe_ThenBadRequestAndNothingIsDeleted() {
	for _, body := range []string{"", "{}", `{"current_password":""}`} {
		rec := suite.deleteMe(body)

		suite.Equal(http.StatusBadRequest, rec.Code, "body %q", body)
		suite.Contains(rec.Body.String(), "VALIDATION_ERROR")
	}
	suite.userRepo.AssertNotCalled(suite.T(), "FindById", mock.Anything, mock.Anything)
	suite.userRepo.AssertNotCalled(suite.T(), "Delete", mock.Anything, mock.Anything)
}

func (suite *deleteAccountTestSuite) Test_GivenDatabaseFailure_WhenDeleteMe_ThenInternalErrorAndTheCookieIsKept() {
	suite.expectUser()
	suite.passwordHasher.On("Compare", "hash", "Pass123#").Return(nil).Once()
	suite.tokenRepo.On("RevokeAllByUserIDAndPurpose", mock.Anything, uint(7), mock.Anything).Return(nil)
	suite.userRepo.On("Delete", mock.Anything, uint(7)).Return(errors.New("db down")).Once()

	rec := suite.deleteMe(`{"current_password":"Pass123#"}`)

	suite.Equal(http.StatusInternalServerError, rec.Code)
	suite.NotContains(rec.Body.String(), "db down")
	suite.Nil(suite.cookie(rec))
}
