package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/framework/auth"
	"github.com/tiagocosta/shipwave-example/internal/mocks"
	"github.com/tiagocosta/shipwave-example/internal/usecase"
)

// adminUsersTestSuite drives the admin routes through the real usecases, with
// the repositories mocked.
type adminUsersTestSuite struct {
	suite.Suite
	userRepo  *mocks.UserRepositoryMock
	tokenRepo *mocks.TokenRepositoryMock
	actions   *mocks.AdminActionRepositoryMock
	handler   *AdminUsersHandler
	admin     *domain.User
	target    *domain.User
}

func TestAdminUsersTestSuite(t *testing.T) {
	suite.Run(t, new(adminUsersTestSuite))
}

func (suite *adminUsersTestSuite) SetupTest() {
	suite.userRepo = new(mocks.UserRepositoryMock)
	suite.tokenRepo = new(mocks.TokenRepositoryMock)
	suite.actions = new(mocks.AdminActionRepositoryMock)
	suite.actions.On("Create", mock.Anything, mock.Anything).Return(nil).Maybe()
	transactor := new(mocks.TransactorMock)
	transactor.On("WithinTransaction", mock.Anything).Return(nil)
	suite.handler = NewAdminUsersHandler(AdminUsersUsecases{
		List:     usecase.NewAdminListUsersUsecase(suite.userRepo),
		Get:      usecase.NewAdminGetUserUsecase(suite.userRepo),
		SetRoles: usecase.NewAdminSetRolesUsecase(transactor, suite.userRepo, suite.actions, domain.NoEvents),
		Block:    usecase.NewAdminBlockUserUsecase(transactor, suite.userRepo, suite.tokenRepo, suite.actions, domain.NoEvents),
		Unblock:  usecase.NewAdminUnblockUserUsecase(transactor, suite.userRepo, suite.actions, domain.NoEvents),
		Delete:   usecase.NewAdminDeleteUserUsecase(transactor, suite.userRepo, suite.tokenRepo, suite.actions, domain.NoEvents),
	})
	suite.admin = &domain.User{ID: 1, Active: true, Roles: []domain.Role{domain.RoleAdmin}}
	createdAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	suite.target = &domain.User{ID: 7, FirstName: "John", LastName: "Smith", Email: "john@example.com",
		Active: true, Password: "hash-of-the-password", CreatedAt: createdAt, UpdatedAt: createdAt}
	// the transaction of a change locks the users and reads the admin again
	suite.userRepo.On("LockUsers", mock.Anything, mock.Anything).Return(nil).Maybe()
	suite.userRepo.On("FindById", mock.Anything, suite.admin.ID).Return(suite.admin, nil).Maybe()
}

// serve calls handler as actor (nil: no authenticated user), with the {id}
// of the path.
func (suite *adminUsersTestSuite) serve(handler http.HandlerFunc, actor *domain.User, method, target, id, body string) *httptest.ResponseRecorder {
	ctx := context.Background()
	if actor != nil {
		ctx = auth.WithAuthentication(ctx, actor, "access-token", nil)
	}
	req := httptest.NewRequestWithContext(ctx, method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.SetPathValue("id", id)
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

func (suite *adminUsersTestSuite) data(rec *httptest.ResponseRecorder) map[string]any {
	suite.Require().Equal(http.StatusOK, rec.Code, rec.Body.String())
	var response struct {
		Data map[string]any `json:"data"`
	}
	suite.Require().NoError(json.Unmarshal(rec.Body.Bytes(), &response), rec.Body.String())
	return response.Data
}

func (suite *adminUsersTestSuite) assertError(rec *httptest.ResponseRecorder, status int, code string) {
	suite.Equal(status, rec.Code, rec.Body.String())
	var response struct {
		Error APIError `json:"error"`
	}
	suite.Require().NoError(json.Unmarshal(rec.Body.Bytes(), &response), rec.Body.String())
	suite.Equal(code, response.Error.Code, rec.Body.String())
}

func (suite *adminUsersTestSuite) Test_GivenAUser_WhenGetUser_ThenItsStateAndRolesWithoutThePassword() {
	blockedAt := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	suite.target.BlockedAt = &blockedAt
	suite.userRepo.On("FindById", mock.Anything, uint(7)).Return(suite.target, nil).Once()

	data := suite.data(suite.serve(suite.handler.GetUser, suite.admin, http.MethodGet, "/admin/users/7", "7", ""))

	suite.Equal(map[string]any{
		"id": float64(7), "first_name": "John", "last_name": "Smith", "email": "john@example.com",
		"active": true, "blocked_at": "2026-02-01T00:00:00Z", "roles": []any{},
		"created_at": "2026-01-02T03:04:05Z", "updated_at": "2026-01-02T03:04:05Z",
	}, data)
}

func (suite *adminUsersTestSuite) Test_GivenAUserNotBlocked_WhenGetUser_ThenBlockedAtIsNull() {
	suite.userRepo.On("FindById", mock.Anything, uint(7)).Return(suite.target, nil).Once()

	data := suite.data(suite.serve(suite.handler.GetUser, suite.admin, http.MethodGet, "/admin/users/7", "7", ""))

	suite.Contains(data, "blocked_at")
	suite.Nil(data["blocked_at"])
}

func (suite *adminUsersTestSuite) Test_GivenPaginationParams_WhenListUsers_ThenThePageOfUsers() {
	page := &domain.PaginatedResult[domain.User]{Items: []domain.User{*suite.target}, TotalItems: 41, Page: 2, PageSize: 20, TotalPages: 3}
	suite.userRepo.On("FindAll", mock.Anything, domain.PaginationParams{Page: 2, PageSize: 20}).Return(page, nil).Once()

	data := suite.data(suite.serve(suite.handler.ListUsers, suite.admin, http.MethodGet, "/admin/users?page=2&page_size=20", "", ""))

	suite.Equal(float64(41), data["total_items"])
	suite.Equal(float64(2), data["page"])
	suite.Equal(float64(20), data["page_size"])
	suite.Equal(float64(3), data["total_pages"])
	items, ok := data["items"].([]any)
	suite.Require().True(ok, "items is a list: %v", data)
	suite.Require().Len(items, 1)
	suite.Equal("john@example.com", items[0].(map[string]any)["email"])
	suite.NotContains(items[0], "password")
}

func (suite *adminUsersTestSuite) Test_GivenNoParams_WhenListUsers_ThenTheDefaultPage() {
	suite.userRepo.On("FindAll", mock.Anything, domain.PaginationParams{Page: 1, PageSize: 10}).
		Return(&domain.PaginatedResult[domain.User]{Page: 1, PageSize: 10}, nil).Once()

	data := suite.data(suite.serve(suite.handler.ListUsers, suite.admin, http.MethodGet, "/admin/users", "", ""))

	suite.Equal([]any{}, data["items"], "[] rather than null")
}

func (suite *adminUsersTestSuite) Test_GivenAnEmail_WhenListUsers_ThenThePageOfThatUser() {
	suite.userRepo.On("FindByEmail", mock.Anything, "john@example.com").Return(suite.target, nil).Once()

	data := suite.data(suite.serve(suite.handler.ListUsers, suite.admin, http.MethodGet, "/admin/users?email=John%40Example.com", "", ""))

	suite.Equal(float64(1), data["total_items"])
	suite.Len(data["items"], 1)
}

func (suite *adminUsersTestSuite) Test_GivenAnInvalidPage_WhenListUsers_ThenBadRequest() {
	for _, query := range []string{"page=abc", "page=0", "page_size=-1", "page_size=1.5"} {
		rec := suite.serve(suite.handler.ListUsers, suite.admin, http.MethodGet, "/admin/users?"+query, "", "")

		suite.assertError(rec, http.StatusBadRequest, domain.CodeInvalidInput)
	}
	suite.Empty(suite.userRepo.Calls)
}

func (suite *adminUsersTestSuite) Test_GivenAnInvalidID_WhenAnActionOnAUser_ThenBadRequest() {
	for name, handler := range map[string]http.HandlerFunc{
		"get":       suite.handler.GetUser,
		"set roles": suite.handler.SetRoles,
		"block":     suite.handler.BlockUser,
		"unblock":   suite.handler.UnblockUser,
		"delete":    suite.handler.DeleteUser,
	} {
		for _, id := range []string{"abc", "0", "-1"} {
			rec := suite.serve(handler, suite.admin, http.MethodPost, "/admin/users/"+id, id, `{"roles":[]}`)

			suite.Equal(http.StatusBadRequest, rec.Code, "%s %s", name, id)
		}
	}
	suite.Empty(suite.userRepo.Calls)
}

func (suite *adminUsersTestSuite) Test_GivenNoAuthenticatedUser_WhenAnyAction_ThenUnauthorized() {
	for name, handler := range map[string]http.HandlerFunc{
		"list":      suite.handler.ListUsers,
		"get":       suite.handler.GetUser,
		"set roles": suite.handler.SetRoles,
		"block":     suite.handler.BlockUser,
		"unblock":   suite.handler.UnblockUser,
		"delete":    suite.handler.DeleteUser,
	} {
		rec := suite.serve(handler, nil, http.MethodPost, "/admin/users/7", "7", `{"roles":[]}`)

		suite.Equal(http.StatusUnauthorized, rec.Code, name)
	}
}

func (suite *adminUsersTestSuite) Test_GivenAUserWhoIsNotAnAdmin_WhenAnyAction_ThenForbiddenAdminOnly() {
	regular := &domain.User{ID: 2, Active: true}
	for name, handler := range map[string]http.HandlerFunc{
		"list":      suite.handler.ListUsers,
		"get":       suite.handler.GetUser,
		"set roles": suite.handler.SetRoles,
		"block":     suite.handler.BlockUser,
		"unblock":   suite.handler.UnblockUser,
		"delete":    suite.handler.DeleteUser,
	} {
		rec := suite.serve(handler, regular, http.MethodPost, "/admin/users/7", "7", `{"roles":["admin"]}`)

		suite.Run(name, func() { suite.assertError(rec, http.StatusForbidden, "ADMIN_ONLY") })
	}
	suite.Empty(suite.userRepo.Calls)
	suite.Empty(suite.tokenRepo.Calls)
}

func (suite *adminUsersTestSuite) Test_GivenRoles_WhenSetRoles_ThenTheUserWithItsNewRoles() {
	reread := *suite.target
	reread.Roles = []domain.Role{domain.RoleAdmin}
	suite.userRepo.On("FindById", mock.Anything, uint(7)).Return(suite.target, nil).Once()
	suite.userRepo.On("GrantRole", mock.Anything, uint(7), domain.RoleAdmin).Return(nil).Once()
	suite.userRepo.On("FindById", mock.Anything, uint(7)).Return(&reread, nil).Once()

	data := suite.data(suite.serve(suite.handler.SetRoles, suite.admin, http.MethodPut, "/admin/users/7/roles", "7", `{"roles":["admin"]}`))

	suite.Equal([]any{"admin"}, data["roles"])
	suite.userRepo.AssertExpectations(suite.T())
}

func (suite *adminUsersTestSuite) Test_GivenAnInvalidBody_WhenSetRoles_ThenBadRequest() {
	for body, code := range map[string]string{
		``:                   "VALIDATION_ERROR",
		`{}`:                 "VALIDATION_ERROR",
		`{"roles":"admin"}`:  "VALIDATION_ERROR",
		`{"roles":["root"]}`: "INVALID_ROLE",
	} {
		rec := suite.serve(suite.handler.SetRoles, suite.admin, http.MethodPut, "/admin/users/7/roles", "7", body)

		suite.Run(body, func() { suite.assertError(rec, http.StatusBadRequest, code) })
	}
	suite.Empty(suite.userRepo.Calls)
}

func (suite *adminUsersTestSuite) Test_GivenTheAdminItself_WhenBlockDeleteOrDropAdmin_ThenBadRequest() {
	for name, call := range map[string]func() *httptest.ResponseRecorder{
		"block": func() *httptest.ResponseRecorder {
			return suite.serve(suite.handler.BlockUser, suite.admin, http.MethodPost, "/admin/users/1/block", "1", "")
		},
		"delete": func() *httptest.ResponseRecorder {
			return suite.serve(suite.handler.DeleteUser, suite.admin, http.MethodDelete, "/admin/users/1", "1", "")
		},
		"drop admin": func() *httptest.ResponseRecorder {
			return suite.serve(suite.handler.SetRoles, suite.admin, http.MethodPut, "/admin/users/1/roles", "1", `{"roles":[]}`)
		},
	} {
		suite.Run(name, func() { suite.assertError(call(), http.StatusBadRequest, "CANNOT_CHANGE_OWN_ACCOUNT") })
	}
}

func (suite *adminUsersTestSuite) Test_GivenAUser_WhenBlockAndUnblock_ThenTheUserInItsNewState() {
	suite.userRepo.On("FindById", mock.Anything, uint(7)).Return(suite.target, nil)
	suite.userRepo.On("Update", mock.Anything, mock.Anything).Return(nil)
	suite.tokenRepo.On("RevokeAllByUserIDAndPurpose", mock.Anything, uint(7), mock.Anything).Return(nil)

	blocked := suite.data(suite.serve(suite.handler.BlockUser, suite.admin, http.MethodPost, "/admin/users/7/block", "7", ""))
	suite.NotNil(blocked["blocked_at"])

	unblocked := suite.data(suite.serve(suite.handler.UnblockUser, suite.admin, http.MethodPost, "/admin/users/7/unblock", "7", ""))
	suite.Nil(unblocked["blocked_at"])
}

func (suite *adminUsersTestSuite) Test_GivenAUser_WhenDeleteUser_ThenAMessage() {
	suite.tokenRepo.On("RevokeAllByUserIDAndPurpose", mock.Anything, uint(7), mock.Anything).Return(nil)
	suite.userRepo.On("Delete", mock.Anything, uint(7)).Return(nil).Once()

	data := suite.data(suite.serve(suite.handler.DeleteUser, suite.admin, http.MethodDelete, "/admin/users/7", "7", ""))

	suite.Equal("user deleted successfully", data["message"])
	suite.userRepo.AssertExpectations(suite.T())
}

func (suite *adminUsersTestSuite) Test_GivenNoSuchUser_WhenAnActionOnIt_ThenNotFound() {
	suite.userRepo.On("FindById", mock.Anything, uint(9)).Return(nil, domain.ErrUserNotFound)
	suite.userRepo.On("Delete", mock.Anything, uint(9)).Return(domain.ErrUserNotFound)
	suite.tokenRepo.On("RevokeAllByUserIDAndPurpose", mock.Anything, uint(9), mock.Anything).Return(nil)

	for name, handler := range map[string]http.HandlerFunc{
		"get":       suite.handler.GetUser,
		"set roles": suite.handler.SetRoles,
		"block":     suite.handler.BlockUser,
		"unblock":   suite.handler.UnblockUser,
		"delete":    suite.handler.DeleteUser,
	} {
		rec := suite.serve(handler, suite.admin, http.MethodPost, "/admin/users/9", "9", `{"roles":["admin"]}`)

		suite.Run(name, func() { suite.assertError(rec, http.StatusNotFound, domain.CodeNotFound) })
	}
}

func (suite *adminUsersTestSuite) actionsHandler() *AdminActionsHandler {
	return NewAdminActionsHandler(usecase.NewAdminListActionsUsecase(suite.actions))
}

func (suite *adminUsersTestSuite) Test_GivenAFilter_WhenListActions_ThenThePageOfActionsWithTheirDetails() {
	at := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	page := &domain.PaginatedResult[domain.AdminAction]{Items: []domain.AdminAction{
		{ID: 3, ActorID: 1, Action: domain.AdminActionSetRoles, TargetID: 7, Details: map[string]any{"after": []any{"admin"}}, CreatedAt: at},
		{ID: 2, ActorID: 1, Action: domain.AdminActionBlockUser, TargetID: 7, CreatedAt: at},
	}, TotalItems: 2, Page: 1, PageSize: 10, TotalPages: 1}
	suite.actions.On("FindAll", mock.Anything, domain.AdminActionFilter{ActorID: 1, TargetID: 7}, domain.PaginationParams{Page: 1, PageSize: 10}).Return(page, nil).Once()

	data := suite.data(suite.serve(suite.actionsHandler().ListActions, suite.admin, http.MethodGet, "/admin/actions?actor_id=1&target_id=7", "", ""))

	suite.Equal(float64(2), data["total_items"])
	suite.Equal([]any{
		map[string]any{"id": float64(3), "actor_id": float64(1), "action": "roles.set", "target_id": float64(7),
			"details": map[string]any{"after": []any{"admin"}}, "created_at": "2026-02-01T00:00:00Z"},
		map[string]any{"id": float64(2), "actor_id": float64(1), "action": "user.block", "target_id": float64(7),
			"details": nil, "created_at": "2026-02-01T00:00:00Z"},
	}, data["items"])
}

func (suite *adminUsersTestSuite) Test_GivenNoFilter_WhenListActions_ThenEveryAction() {
	suite.actions.On("FindAll", mock.Anything, domain.AdminActionFilter{}, domain.PaginationParams{Page: 2, PageSize: 5}).
		Return(&domain.PaginatedResult[domain.AdminAction]{Page: 2, PageSize: 5}, nil).Once()

	data := suite.data(suite.serve(suite.actionsHandler().ListActions, suite.admin, http.MethodGet, "/admin/actions?page=2&page_size=5", "", ""))

	suite.Equal([]any{}, data["items"], "[] rather than null")
	suite.actions.AssertExpectations(suite.T())
}

func (suite *adminUsersTestSuite) Test_GivenAnInvalidQuery_WhenListActions_ThenBadRequest() {
	for _, query := range []string{"actor_id=x", "actor_id=0", "target_id=-1", "page=0", "page_size=x"} {
		rec := suite.serve(suite.actionsHandler().ListActions, suite.admin, http.MethodGet, "/admin/actions?"+query, "", "")

		suite.assertError(rec, http.StatusBadRequest, domain.CodeInvalidInput)
	}
	suite.actions.AssertNotCalled(suite.T(), "FindAll", mock.Anything, mock.Anything, mock.Anything)
}

func (suite *adminUsersTestSuite) Test_GivenAUserWhoIsNotAnAdminOrNone_WhenListActions_ThenRefused() {
	suite.assertError(suite.serve(suite.actionsHandler().ListActions, &domain.User{ID: 2, Active: true}, http.MethodGet, "/admin/actions", "", ""),
		http.StatusForbidden, "ADMIN_ONLY")
	suite.Equal(http.StatusUnauthorized, suite.serve(suite.actionsHandler().ListActions, nil, http.MethodGet, "/admin/actions", "", "").Code)
	suite.actions.AssertNotCalled(suite.T(), "FindAll", mock.Anything, mock.Anything, mock.Anything)
}
