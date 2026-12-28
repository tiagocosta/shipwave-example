package domain

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type errorTestSuite struct {
	suite.Suite
}

func TestErrorTestSuite(t *testing.T) {
	suite.Run(t, new(errorTestSuite))
}

func (suite *errorTestSuite) Test_GivenAnError_WhenNewError_ThenItIsOfItsKind() {
	err := NewError(ErrConflict, "PLATE_IN_USE", "plate already in use")

	suite.ErrorIs(err, ErrConflict)
	suite.NotErrorIs(err, ErrNotFound)
	suite.Equal(ErrConflict, errors.Unwrap(err))
	suite.Equal("PLATE_IN_USE", err.Code)
	suite.Equal("plate already in use", err.Message)
	suite.Equal("plate already in use", err.Error())
}

func (suite *errorTestSuite) Test_GivenAWrappedError_WhenErrorsIs_ThenItIsStillOfItsKind() {
	sentinel := NewError(ErrNotFound, "CAR_NOT_FOUND", "car not found")
	err := fmt.Errorf("find car 7: %w", sentinel)

	suite.ErrorIs(err, sentinel)
	suite.ErrorIs(err, ErrNotFound)
}

func (suite *errorTestSuite) Test_GivenADomainError_WhenAsError_ThenReturnIt() {
	sentinel := NewError(ErrForbidden, "NOT_THE_OWNER", "only the owner can do it")

	for _, err := range []error{sentinel, fmt.Errorf("update car: %w", sentinel)} {
		e, ok := AsError(err)

		suite.Require().True(ok, "%v", err)
		suite.Same(sentinel, e, "%v", err)
	}
}

func (suite *errorTestSuite) Test_GivenAnErrorThatWrapsAKind_WhenAsError_ThenItGetsTheCodeOfTheKind() {
	cases := []struct {
		kind error
		code string
	}{
		{ErrInvalid, CodeInvalidInput},
		{ErrUnauthorized, CodeUnauthorized},
		{ErrForbidden, CodeForbidden},
		{ErrNotFound, CodeNotFound},
		{ErrConflict, CodeConflict},
		{ErrTooManyRequests, CodeTooManyRequests},
		{ErrUnavailable, CodeUnavailable},
	}

	for _, tc := range cases {
		for _, err := range []error{tc.kind, fmt.Errorf("car %w", tc.kind)} {
			e, ok := AsError(err)

			suite.Require().True(ok, "%v", err)
			suite.Equal(tc.code, e.Code, "%v", err)
			suite.Equal(err.Error(), e.Message, "%v", err)
			suite.ErrorIs(e, tc.kind, "%v", err)
		}
	}
}

func (suite *errorTestSuite) Test_GivenAnErrorWithoutKind_WhenAsError_ThenNotOk() {
	for _, err := range []error{nil, errors.New("connection refused"), fmt.Errorf("query: %w", errors.New("timeout"))} {
		e, ok := AsError(err)

		suite.False(ok, "%v", err)
		suite.Nil(e, "%v", err)
	}
}

func (suite *errorTestSuite) Test_GivenAnErrorWithAWait_WhenRetryAfter_ThenGiveTheWaitAndKeepTheError() {
	sentinel := NewError(ErrTooManyRequests, "TOO_MANY_ATTEMPTS", "too many attempts")

	for _, err := range []error{WithRetryAfter(sentinel, time.Minute), fmt.Errorf("login: %w", WithRetryAfter(sentinel, time.Minute))} {
		after, ok := RetryAfter(err)

		suite.True(ok, "%v", err)
		suite.Equal(time.Minute, after, "%v", err)
		suite.ErrorIs(err, ErrTooManyRequests, "%v", err)
		suite.Contains(err.Error(), "too many attempts")
		e, ok := AsError(err)
		suite.Require().True(ok, "%v", err)
		suite.Same(sentinel, e, "the client gets its code and message")
	}
}

func (suite *errorTestSuite) Test_GivenAnErrorWithoutAWait_WhenRetryAfter_ThenNotOk() {
	for _, err := range []error{nil, ErrTooManyRequests, NewError(ErrTooManyRequests, "TOO_MANY_ATTEMPTS", "too many attempts")} {
		after, ok := RetryAfter(err)

		suite.False(ok, "%v", err)
		suite.Zero(after, "%v", err)
	}
}

func (suite *errorTestSuite) Test_GivenErrServiceUnavailable_WhenAsErrorAndRetryAfter_ThenItIsUnavailableForASecond() {
	err := fmt.Errorf("respond: %w", ErrServiceUnavailable)

	e, ok := AsError(err)
	suite.Require().True(ok)
	suite.ErrorIs(e, ErrUnavailable)
	suite.Equal(CodeUnavailable, e.Code)
	suite.Equal("the service is temporarily unavailable, try again shortly", e.Message)
	after, ok := RetryAfter(err)
	suite.True(ok)
	suite.Equal(time.Second, after)
}
