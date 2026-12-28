package messaging

import (
	"testing"

	"github.com/stretchr/testify/suite"
)

type topologyTestSuite struct {
	suite.Suite
}

func TestTopologyTestSuite(t *testing.T) {
	suite.Run(t, new(topologyTestSuite))
}

// A queue given to a consumer must be declared, or the consumers stop at
// startup: the queue does not exist.
func (suite *topologyTestSuite) Test_GivenTheQueuesOfTheConsumers_ThenTheTopologyDeclaresThem() {
	suite.Contains(queues, SendWelcomeEmailQueue)
}
