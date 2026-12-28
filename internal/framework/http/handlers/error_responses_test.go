package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/tiagocosta/shipwave-example/internal/framework/auth"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/framework/http/middlewares"
	"github.com/tiagocosta/shipwave-example/internal/mocks"
	"github.com/tiagocosta/shipwave-example/internal/usecase"
	"github.com/tiagocosta/shipwave/pkg/authcookie"
)

// errorResponsesTestSuite checks that every known error is answered with its
// HTTP status, never with a 500, and the handlers that read path parameters.
type errorResponsesTestSuite struct {
	suite.Suite
	userRepo     *mocks.UserRepositoryMock
	tokenManager *mocks.TokenManagerMock
	router       *http.ServeMux
	sessionID    uuid.UUID
}

func TestErrorResponsesTestSuite(t *testing.T) {
	suite.Run(t, new(errorResponsesTestSuite))
}

func (suite *errorResponsesTestSuite) SetupTest() {
	suite.userRepo = new(mocks.UserRepositoryMock)
	suite.tokenManager = new(mocks.TokenManagerMock)
	suite.sessionID = uuid.New()

	inSession := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			ctx := auth.WithAuthentication(r.Context(), &domain.User{ID: 1, Active: true}, "access-token", &suite.sessionID)
			h(w, r.WithContext(ctx))
		}
	}

	passwordHasher := new(mocks.PasswordHasherMock)
	passwordHasher.On("Hash", mock.Anything).Return("hashed", nil)
	transactor := new(mocks.TransactorMock)
	transactor.On("WithinTransaction", mock.Anything).Return(nil)
	createUser := usecase.NewCreateUserUsecase(transactor, suite.userRepo, new(mocks.TokenRepositoryMock), passwordHasher,
		new(mocks.TokenGeneratorMock), time.Hour, new(mocks.MailerMock))

	r := http.NewServeMux()
	r.HandleFunc("POST /users", NewRegistrationHandler(RegistrationUsecases{SignUp: createUser}).SignUp)
	// parseID is the helper for your handlers that read an {id}
	r.HandleFunc("GET /things/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID(r, "id")
		if err != nil {
			RespondError(w, r, err)
			return
		}
		RespondSuccess(w, id)
	})
	r.HandleFunc("DELETE /sessions/{session_id}",
		inSession(NewSessionsHandler(SessionsUsecases{Revoke: usecase.NewRevokeSessionByIDUsecase(suite.tokenManager)}).Revoke))
	suite.router = r
}

func (suite *errorResponsesTestSuite) send(method, route, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, route, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	suite.router.ServeHTTP(rec, req)
	return rec
}

func (suite *errorResponsesTestSuite) assertError(rec *httptest.ResponseRecorder, status int, code string) {
	suite.Equal(status, rec.Code, rec.Body.String())

	var response APIResponse[any]
	suite.Require().NoError(json.Unmarshal(rec.Body.Bytes(), &response), rec.Body.String())
	suite.Require().NotNil(response.Error, rec.Body.String())
	suite.Equal(code, response.Error.Code)
	suite.NotEmpty(response.Error.Message)
}

func (suite *errorResponsesTestSuite) Test_GivenKnownErrors_WhenRespondError_ThenTheyAreMappedToTheirStatus() {
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{domain.ErrFirstNameEmpty, http.StatusBadRequest, "INVALID_INPUT"},
		{domain.ErrLastNameEmpty, http.StatusBadRequest, "INVALID_INPUT"},
		{domain.ErrEmailEmpty, http.StatusBadRequest, "INVALID_INPUT"},
		{domain.ErrPasswordTooShort, http.StatusBadRequest, "INVALID_INPUT"},
		{domain.ErrPasswordNoNumber, http.StatusBadRequest, "INVALID_INPUT"},
		{domain.ErrPasswordNoUpper, http.StatusBadRequest, "INVALID_INPUT"},
		{domain.ErrPasswordNoSpecialCharacter, http.StatusBadRequest, "INVALID_INPUT"},
		{usecase.ErrSamePassword, http.StatusBadRequest, "INVALID_INPUT"},
		{ErrInvalidID, http.StatusBadRequest, "INVALID_INPUT"},
		{ErrInvalidSessionID, http.StatusBadRequest, "INVALID_INPUT"},
		{usecase.ErrCannotRevokeCurrentSession, http.StatusBadRequest, "CANNOT_REVOKE_CURRENT_SESSION"},
		{domain.ErrTokenNotFound, http.StatusBadRequest, "INVALID_OR_EXPIRED_TOKEN"},
		{domain.ErrTokenExpired, http.StatusBadRequest, "INVALID_OR_EXPIRED_TOKEN"},
		{domain.ErrTokenRevoked, http.StatusBadRequest, "INVALID_OR_EXPIRED_TOKEN"},
		{usecase.ErrInvalidCredentials, http.StatusUnauthorized, "INVALID_CREDENTIALS"},
		{usecase.ErrWrongCurrentPassword, http.StatusUnauthorized, "WRONG_CURRENT_PASSWORD"},
		{domain.ErrUnauthorized, http.StatusUnauthorized, domain.CodeUnauthorized},
		{authcookie.ErrMissingToken, http.StatusUnauthorized, "MISSING_REFRESH_TOKEN"},
		{domain.ErrUserInactive, http.StatusForbidden, "ACCOUNT_INACTIVE"},
		{domain.ErrForbidden, http.StatusForbidden, "FORBIDDEN"},
		{authcookie.ErrOriginNotAllowed, http.StatusForbidden, "ORIGIN_NOT_ALLOWED"},
		{domain.ErrNotFound, http.StatusNotFound, "NOT_FOUND"},
		{domain.ErrUserNotFound, http.StatusNotFound, "NOT_FOUND"},
		{ErrRouteNotFound, http.StatusNotFound, "ROUTE_NOT_FOUND"},
		{ErrEmptyBody, http.StatusBadRequest, "VALIDATION_ERROR"},
		{ErrInvalidBody, http.StatusBadRequest, "VALIDATION_ERROR"},
		{ErrBodyTooLarge, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE"},
		{ErrMethodNotAllowed, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED"},
		{domain.ErrUserAlreadyActive, http.StatusConflict, "ACCOUNT_ALREADY_ACTIVE"},
		{domain.ErrEmailAlreadyInUse, http.StatusConflict, "EMAIL_ALREADY_IN_USE"},
		{domain.ErrTooManyAttempts, http.StatusTooManyRequests, "TOO_MANY_ATTEMPTS"},
		{domain.WithRetryAfter(domain.ErrTooManyAttempts, time.Minute), http.StatusTooManyRequests, "TOO_MANY_ATTEMPTS"},
		// the categories alone, and errors of the app built on them
		{domain.ErrInvalid, http.StatusBadRequest, "INVALID_INPUT"},
		{domain.ErrConflict, http.StatusConflict, "CONFLICT"},
		{domain.ErrTooManyRequests, http.StatusTooManyRequests, "TOO_MANY_REQUESTS"},
		{domain.ErrUnavailable, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE"},
		{domain.ErrServiceUnavailable, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE"},
		{domain.ErrPasswordHasherBusy, http.StatusServiceUnavailable, "SERVER_BUSY"},
		{fmt.Errorf("car %w", domain.ErrNotFound), http.StatusNotFound, "NOT_FOUND"},
		{domain.NewError(domain.ErrConflict, "PLATE_IN_USE", "plate already in use"), http.StatusConflict, "PLATE_IN_USE"},
		{domain.NewError(domain.ErrForbidden, "NOT_THE_OWNER", "only the owner can do it"), http.StatusForbidden, "NOT_THE_OWNER"},
	}

	for _, tc := range cases {
		// the error as is, and wrapped by a repository or usecase
		for _, err := range []error{tc.err, fmt.Errorf("context: %w", tc.err)} {
			status, code, message := mapDomainError(err)

			suite.Equal(tc.status, status, "%v", err)
			suite.Equal(tc.code, code, "%v", err)
			suite.NotEmpty(message, "%v", err)
		}
	}
}

func (suite *errorResponsesTestSuite) Test_GivenAnErrorWithAWait_WhenRespondError_ThenRetryAfterInWholeSecondsRoundedUp() {
	cases := []struct {
		after time.Duration
		want  string
	}{
		{90 * time.Second, "90"},
		{1500 * time.Millisecond, "2"},
		{time.Millisecond, "1"},
		{0, "1"},
	}

	for _, tc := range cases {
		rec := httptest.NewRecorder()

		RespondError(rec, httptest.NewRequest(http.MethodGet, "/", nil), fmt.Errorf("login: %w", domain.WithRetryAfter(domain.ErrTooManyAttempts, tc.after)))

		suite.assertError(rec, http.StatusTooManyRequests, "TOO_MANY_ATTEMPTS")
		suite.Equal(tc.want, rec.Header().Get("Retry-After"), "%v", tc.after)
	}
}

func (suite *errorResponsesTestSuite) Test_GivenAnErrorWithoutAWait_WhenRespondError_ThenNoRetryAfter() {
	rec := httptest.NewRecorder()

	RespondError(rec, httptest.NewRequest(http.MethodGet, "/", nil), domain.ErrTooManyAttempts)

	suite.assertError(rec, http.StatusTooManyRequests, "TOO_MANY_ATTEMPTS")
	suite.Empty(rec.Header().Get("Retry-After"))
}

func (suite *errorResponsesTestSuite) Test_GivenUnknownError_WhenRespondError_ThenTheDetailIsNotLeaked() {
	status, code, message := mapDomainError(errors.New("pq: connection refused at 10.0.0.5"))

	suite.Equal(http.StatusInternalServerError, status)
	suite.Equal("INTERNAL_SERVER_ERROR", code)
	suite.NotContains(message, "10.0.0.5")
}

func (suite *errorResponsesTestSuite) Test_GivenADomainError_WhenRespondError_ThenItsOwnMessageIsSent() {
	cases := []struct {
		err     error
		message string
	}{
		// a domain.Error keeps its message, even wrapped with internal context
		{domain.ErrUserNotFound, "user not found"},
		{fmt.Errorf("find user 7: %w", domain.ErrUserNotFound), "user not found"},
		{fmt.Errorf("login: %w", usecase.ErrInvalidCredentials), "invalid email or password"},
		{domain.ErrTokenExpired, "the provided token is invalid or has expired"},
		// an error that only wraps a category is sent as it reads
		{fmt.Errorf("car %w", domain.ErrNotFound), "car not found"},
	}

	for _, tc := range cases {
		_, _, message := mapDomainError(tc.err)

		suite.Equal(tc.message, message, "%v", tc.err)
	}
}

func (suite *errorResponsesTestSuite) Test_GivenInvalidID_WhenParseID_ThenBadRequest() {
	for _, id := range []string{"abc", "0", "-1", "1.5", "99999999999999999999999"} {
		suite.assertError(suite.send(http.MethodGet, "/things/"+id, ""), http.StatusBadRequest, "INVALID_INPUT")
	}
}

func (suite *errorResponsesTestSuite) Test_GivenPositiveID_WhenParseID_ThenReturnIt() {
	rec := suite.send(http.MethodGet, "/things/42", "")

	suite.Equal(http.StatusOK, rec.Code, rec.Body.String())
	suite.JSONEq(`{"data": 42}`, rec.Body.String())
}

func (suite *errorResponsesTestSuite) Test_GivenInvalidSessionID_WhenRevokeSession_ThenBadRequest() {
	suite.assertError(suite.send(http.MethodDelete, "/sessions/not-a-uuid", ""), http.StatusBadRequest, "INVALID_INPUT")
}

func (suite *errorResponsesTestSuite) Test_GivenCurrentSession_WhenRevokeSession_ThenBadRequest() {
	rec := suite.send(http.MethodDelete, "/sessions/"+suite.sessionID.String(), "")

	suite.assertError(rec, http.StatusBadRequest, "CANNOT_REVOKE_CURRENT_SESSION")
	suite.tokenManager.AssertNotCalled(suite.T(), "RevokeSessionByID", mock.Anything, mock.Anything, mock.Anything)
}

func (suite *errorResponsesTestSuite) Test_GivenEmailInUse_WhenCreateUser_ThenConflict() {
	suite.userRepo.On("FindByEmail", mock.Anything, "taken@test.com").Return(&domain.User{ID: 9, Email: "taken@test.com"}, nil)

	rec := suite.send(http.MethodPost, "/users",
		`{"first_name":"First","last_name":"Last","email":"taken@test.com","password":"Pass123#"}`)

	suite.assertError(rec, http.StatusConflict, "EMAIL_ALREADY_IN_USE")
}

func (suite *errorResponsesTestSuite) Test_GivenPasswordWithoutSpecialCharacter_WhenCreateUser_ThenBadRequest() {
	rec := suite.send(http.MethodPost, "/users",
		`{"first_name":"First","last_name":"Last","email":"new@test.com","password":"Pass1234"}`)

	suite.assertError(rec, http.StatusBadRequest, "INVALID_INPUT")
}

func (suite *errorResponsesTestSuite) Test_GivenAResponse_WhenRespond_ThenItIsJSON() {
	cases := map[string]struct {
		respond func(w http.ResponseWriter)
		status  int
		body    string
	}{
		"success": {func(w http.ResponseWriter) { RespondSuccess(w, map[string]int{"id": 1}) }, http.StatusOK, `{"data":{"id":1}}`},
		"created": {func(w http.ResponseWriter) { RespondCreated(w, map[string]int{"id": 1}) }, http.StatusCreated, `{"data":{"id":1}}`},
		"message": {func(w http.ResponseWriter) { RespondMessage(w, "done") }, http.StatusOK, `{"data":{"message":"done"}}`},
		"error": {func(w http.ResponseWriter) {
			RespondError(w, httptest.NewRequest(http.MethodGet, "/", nil), domain.ErrNotFound)
		}, http.StatusNotFound, `{"error":{"code":"NOT_FOUND","message":"` + domain.ErrNotFound.Error() + `"}}`},
	}

	for name, tc := range cases {
		rec := httptest.NewRecorder()
		tc.respond(rec)

		suite.Equal(tc.status, rec.Code, name)
		suite.Equal("application/json; charset=utf-8", rec.Header().Get("Content-Type"), name)
		suite.JSONEq(tc.body, rec.Body.String(), name)
	}
}

func (suite *errorResponsesTestSuite) Test_GivenNoContent_WhenRespond_ThenNoBody() {
	rec := httptest.NewRecorder()

	RespondNoContent(rec)

	suite.Equal(http.StatusNoContent, rec.Code)
	suite.Empty(rec.Body.String())
}

// A value that cannot be encoded is a bug of the handler: the client gets a
// 500 in the API's format, not a half-written body.
func (suite *errorResponsesTestSuite) Test_GivenAValueThatCannotBeEncoded_WhenRespond_ThenInternalServerError() {
	rec := httptest.NewRecorder()

	RespondSuccess(rec, map[string]any{"f": func() {}})

	suite.Equal(http.StatusInternalServerError, rec.Code)
	suite.JSONEq(`{"error":{"code":"INTERNAL_SERVER_ERROR","message":"`+middlewares.MessageInternalServerError+`"}}`, rec.Body.String())
}
