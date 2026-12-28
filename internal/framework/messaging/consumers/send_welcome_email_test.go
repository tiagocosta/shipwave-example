package consumers

import (
	"context"
	"errors"
	"testing"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/amqpx"
)

// fakeWelcomer records the users it welcomes.
type fakeWelcomer struct {
	users []uint
	err   error
}

func (w *fakeWelcomer) Execute(_ context.Context, userID uint) error {
	w.users = append(w.users, userID)
	return w.err
}

type sendWelcomeEmailTestSuite struct {
	suite.Suite
	welcomer *fakeWelcomer
	consumer *SendWelcomeEmail
}

func TestSendWelcomeEmailTestSuite(t *testing.T) {
	suite.Run(t, new(sendWelcomeEmailTestSuite))
}

func (suite *sendWelcomeEmailTestSuite) SetupTest() {
	suite.welcomer = &fakeWelcomer{}
	suite.consumer = NewSendWelcomeEmail(suite.welcomer)
}

func (suite *sendWelcomeEmailTestSuite) handle(body string) error {
	return suite.consumer.Handle(context.Background(), amqp.Delivery{Type: "users.activated", Body: []byte(body)})
}

func (suite *sendWelcomeEmailTestSuite) Test_GivenAUserActivated_WhenHandle_ThenTheUserIsWelcomed() {
	err := suite.handle(`{"user_id":7,"activated_at":"2026-12-22T10:00:00Z"}`)

	suite.NoError(err)
	suite.Equal([]uint{7}, suite.welcomer.users)
}

func (suite *sendWelcomeEmailTestSuite) Test_GivenTheUseCaseFails_WhenHandle_ThenItsErrorIsRetried() {
	suite.welcomer.err = errors.New("smtp down")

	err := suite.handle(`{"user_id":7}`)

	suite.ErrorIs(err, suite.welcomer.err)
	suite.False(amqpx.IsPermanent(err))
}

func (suite *sendWelcomeEmailTestSuite) Test_GivenABodyThatIsNotJSON_WhenHandle_ThenTheFailureIsPermanent() {
	err := suite.handle("not json")

	suite.Require().Error(err)
	suite.True(amqpx.IsPermanent(err), "a new attempt would not decode it")
	suite.ErrorContains(err, "decode users.activated")
	suite.Empty(suite.welcomer.users)
}

func (suite *sendWelcomeEmailTestSuite) Test_GivenAnEventWithoutUser_WhenHandle_ThenTheFailureIsPermanent() {
	err := suite.handle(`{}`)

	suite.True(amqpx.IsPermanent(err))
	suite.ErrorContains(err, "no user_id")
	suite.Empty(suite.welcomer.users)
}
