package servers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type statusErrorTestSuite struct {
	suite.Suite
	logs        *bytes.Buffer
	defaultLogs *slog.Logger
}

func TestStatusErrorTestSuite(t *testing.T) {
	suite.Run(t, new(statusErrorTestSuite))
}

func (suite *statusErrorTestSuite) SetupTest() {
	suite.logs = new(bytes.Buffer)
	suite.defaultLogs = slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(suite.logs, nil)))
}

func (suite *statusErrorTestSuite) TearDownTest() {
	slog.SetDefault(suite.defaultLogs)
}

// errorInfo returns the ErrorInfo detail of a status error.
func (suite *statusErrorTestSuite) errorInfo(err error) *errdetails.ErrorInfo {
	for _, detail := range status.Convert(err).Details() {
		if info, ok := detail.(*errdetails.ErrorInfo); ok {
			return info
		}
	}
	suite.Fail("no ErrorInfo detail", "%v", err)
	return nil
}

func (suite *statusErrorTestSuite) Test_GivenADomainError_WhenStatusError_ThenItHasTheCodeOfItsKind() {
	cases := []struct {
		err     error
		code    codes.Code
		reason  string
		message string
	}{
		{domain.NewError(domain.ErrInvalid, "PLATE_INVALID", "invalid plate"), codes.InvalidArgument, "PLATE_INVALID", "invalid plate"},
		{domain.NewError(domain.ErrUnauthorized, "BAD_KEY", "invalid key"), codes.Unauthenticated, "BAD_KEY", "invalid key"},
		{domain.NewError(domain.ErrForbidden, "NOT_THE_OWNER", "only the owner can do it"), codes.PermissionDenied, "NOT_THE_OWNER", "only the owner can do it"},
		{domain.NewError(domain.ErrNotFound, "CAR_NOT_FOUND", "car not found"), codes.NotFound, "CAR_NOT_FOUND", "car not found"},
		{domain.NewError(domain.ErrConflict, "PLATE_IN_USE", "plate already in use"), codes.AlreadyExists, "PLATE_IN_USE", "plate already in use"},
		// wrapped with internal context, it keeps its own message
		{fmt.Errorf("save car 7: %w", domain.NewError(domain.ErrConflict, "PLATE_IN_USE", "plate already in use")), codes.AlreadyExists, "PLATE_IN_USE", "plate already in use"},
		// an error that only wraps a category gets the category's code
		{fmt.Errorf("car %w", domain.ErrNotFound), codes.NotFound, domain.CodeNotFound, "car not found"},
		{domain.ErrConflict, codes.AlreadyExists, domain.CodeConflict, domain.ErrConflict.Error()},
		{domain.NewError(domain.ErrTooManyRequests, "TOO_MANY_ATTEMPTS", "too many attempts"), codes.ResourceExhausted, "TOO_MANY_ATTEMPTS", "too many attempts"},
		{domain.ErrTooManyRequests, codes.ResourceExhausted, domain.CodeTooManyRequests, domain.ErrTooManyRequests.Error()},
		{domain.NewError(domain.ErrUnavailable, "SERVER_BUSY", "the server is busy"), codes.Unavailable, "SERVER_BUSY", "the server is busy"},
		{domain.ErrUnavailable, codes.Unavailable, domain.CodeUnavailable, domain.ErrUnavailable.Error()},
	}

	for _, tc := range cases {
		err := statusError(context.Background(), tc.err)

		suite.Equal(tc.code, status.Code(err), "%v", tc.err)
		suite.Equal(tc.message, status.Convert(err).Message(), "%v", tc.err)
		info := suite.errorInfo(err)
		suite.Require().NotNil(info)
		suite.Equal(tc.reason, info.GetReason(), "%v", tc.err)
		suite.Equal(errorDomain, info.GetDomain(), "%v", tc.err)
	}
	suite.Empty(suite.logs.String(), "the domain errors are answers, not failures")
}

// retryInfo returns the RetryInfo detail of a status error, or nil.
func retryInfo(err error) *errdetails.RetryInfo {
	for _, detail := range status.Convert(err).Details() {
		if info, ok := detail.(*errdetails.RetryInfo); ok {
			return info
		}
	}
	return nil
}

func (suite *statusErrorTestSuite) Test_GivenAnErrorWithAWait_WhenStatusError_ThenItHasARetryInfoBesidesTheErrorInfo() {
	tooMany := domain.NewError(domain.ErrTooManyRequests, "TOO_MANY_ATTEMPTS", "too many attempts")

	err := statusError(context.Background(), fmt.Errorf("login: %w", domain.WithRetryAfter(tooMany, 90*time.Second)))

	suite.Equal(codes.ResourceExhausted, status.Code(err))
	info := suite.errorInfo(err)
	suite.Require().NotNil(info)
	suite.Equal("TOO_MANY_ATTEMPTS", info.GetReason())
	retry := retryInfo(err)
	suite.Require().NotNil(retry)
	suite.Equal(90*time.Second, retry.GetRetryDelay().AsDuration())
}

func (suite *statusErrorTestSuite) Test_GivenAnErrorWithoutAWait_WhenStatusError_ThenNoRetryInfo() {
	err := statusError(context.Background(), domain.ErrTooManyRequests)

	suite.Nil(retryInfo(err))
}

func (suite *statusErrorTestSuite) Test_GivenAStatusError_WhenStatusError_ThenItIsReturnedAsIs() {
	original := status.Error(codes.FailedPrecondition, "car is sold")

	suite.Equal(original, statusError(context.Background(), original))
}

func (suite *statusErrorTestSuite) Test_GivenAnUnknownError_WhenStatusError_ThenInternalWithoutTheDetail() {
	err := statusError(context.Background(), errors.New("pq: connection refused at 10.0.0.5"))

	suite.Equal(codes.Internal, status.Code(err))
	suite.Equal("internal server error", status.Convert(err).Message())
	suite.Empty(status.Convert(err).Details())
	suite.Contains(suite.logs.String(), "10.0.0.5", "the cause is logged")
}

// The database down or out of connections: Unavailable with a RetryInfo, which
// the client may retry; the cause is logged at warn level, not sent.
func (suite *statusErrorTestSuite) Test_GivenTheDatabaseUnavailable_WhenStatusError_ThenUnavailableWithARetryInfo() {
	err := statusError(context.Background(), fmt.Errorf("find car: %w", &pgconn.PgError{Code: "53300", Message: "too many clients at 10.0.0.5"}))

	suite.Equal(codes.Unavailable, status.Code(err))
	suite.Equal("the service is temporarily unavailable, try again shortly", status.Convert(err).Message())
	info := suite.errorInfo(err)
	suite.Require().NotNil(info)
	suite.Equal(domain.CodeUnavailable, info.GetReason())
	retry := retryInfo(err)
	suite.Require().NotNil(retry)
	suite.Equal(time.Second, retry.GetRetryDelay().AsDuration())
	suite.Contains(suite.logs.String(), "level=WARN msg=\"grpc call unavailable\"")
	suite.Contains(suite.logs.String(), "10.0.0.5", "the cause is logged")
}
