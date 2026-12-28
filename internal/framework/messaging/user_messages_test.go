package messaging

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
)

// The messages of the user events: the contract other apps read.
type userMessagesTestSuite struct {
	suite.Suite
}

func TestUserMessagesTestSuite(t *testing.T) {
	suite.Run(t, new(userMessagesTestSuite))
}

func (suite *userMessagesTestSuite) Test_GivenAUserActivated_WhenEncode_ThenItsMessageHasTheContractFields() {
	at := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

	body, err := Encode(domain.UserActivated{UserID: 7, ActivatedAt: at})

	suite.Require().NoError(err)
	suite.JSONEq(`{"user_id":7,"activated_at":"2026-12-22T10:00:00Z"}`, string(body))
}

func (suite *userMessagesTestSuite) Test_GivenTheMessageOfAUserActivated_WhenDecoded_ThenItHasTheEvent() {
	at := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	body, err := Encode(domain.UserActivated{UserID: 7, ActivatedAt: at})
	suite.Require().NoError(err)

	var msg UserActivatedMessage
	suite.Require().NoError(json.Unmarshal(body, &msg))

	suite.Equal(UserActivatedMessage{UserID: 7, ActivatedAt: at}, msg)
}
