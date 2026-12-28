package messaging

import (
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
)

// unknownEvent is an event Encode has no message for.
type unknownEvent struct{}

func (unknownEvent) EventName() string { return "tests.unknown" }

type messagesTestSuite struct {
	suite.Suite
}

func TestMessagesTestSuite(t *testing.T) {
	suite.Run(t, new(messagesTestSuite))
}

func (suite *messagesTestSuite) Test_GivenAnEventWithoutMessage_WhenEncode_ThenFails() {
	body, err := Encode(unknownEvent{})

	suite.ErrorIs(err, ErrNoMessage)
	suite.EqualError(err, "no message for the event tests.unknown: add it to messaging.Encode")
	suite.Nil(body)
}

// The messages of the account events are a contract other apps read: their
// JSON is pinned here.
func (suite *messagesTestSuite) Test_GivenTheAccountEvents_WhenEncode_ThenTheirContract() {
	at := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	for _, tc := range []struct {
		event domain.Event
		json  string
	}{
		{domain.UserBlocked{UserID: 7, ActorID: 1, At: at}, `{"user_id":7,"actor_id":1,"blocked_at":"2026-03-04T05:06:07Z"}`},
		{domain.UserUnblocked{UserID: 7, ActorID: 1, At: at}, `{"user_id":7,"actor_id":1,"unblocked_at":"2026-03-04T05:06:07Z"}`},
		{domain.UserRolesChanged{UserID: 7, ActorID: 1, Roles: []domain.Role{domain.RoleAdmin, "support"}, At: at}, `{"user_id":7,"actor_id":1,"roles":["admin","support"],"changed_at":"2026-03-04T05:06:07Z"}`},
		{domain.UserRolesChanged{UserID: 7, ActorID: 1, At: at}, `{"user_id":7,"actor_id":1,"roles":[],"changed_at":"2026-03-04T05:06:07Z"}`},
		{domain.UserDeleted{UserID: 7, ActorID: 1, At: at}, `{"user_id":7,"actor_id":1,"deleted_at":"2026-03-04T05:06:07Z"}`},
	} {
		body, err := Encode(tc.event)

		suite.Require().NoError(err, tc.event.EventName())
		suite.JSONEq(tc.json, string(body), tc.event.EventName())
	}
}

func (suite *messagesTestSuite) Test_GivenTheAccountEvents_WhenEventName_ThenTheirRoutingKeys() {
	suite.Equal("users.blocked", domain.UserBlocked{}.EventName())
	suite.Equal("users.unblocked", domain.UserUnblocked{}.EventName())
	suite.Equal("users.roles_changed", domain.UserRolesChanged{}.EventName())
	suite.Equal("users.deleted", domain.UserDeleted{}.EventName())
}
