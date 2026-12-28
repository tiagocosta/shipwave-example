package messaging

import (
	"fmt"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/tiagocosta/shipwave/pkg/amqpx"
)

// AppID names the app in the messages it publishes, as their AppId: the
// consumers of other apps, and the copies in their retry and dead letter
// queues, tell where a message came from.
const AppID = "shipwave-example"

// EventsExchange is the topic exchange the app publishes its events to, with
// the event name as the routing key (see domain.Event). The apps that react
// to them, this one included, bind their own queues to it, such as
// "shipwave-example.events" with "users.*".
const EventsExchange = AppID + ".events"

// exchanges are the exchanges the app declares: its own, and those of the
// other apps whose events it consumes (make consumer --from), such as
//
//	const PaymentsEvents = "payments.events"
//
// Each app declares them the same way (durable topic exchanges), so the app
// that consumes can start before the one that publishes: its queue is bound,
// and keeps the events, from the start.
var exchanges = []string{EventsExchange}

// queues are the queues of the app's consumers, declared with their retry
// and dead letter queues (see amqpx.Queue). Declare each one as a variable,
// which the engine gives to its handler (registerConsumers):
//
//	var SendWelcomeEmailQueue = amqpx.Queue{
//		Name:     "shipwave-example.send-welcome-email",
//		Bindings: []amqpx.Binding{{Exchange: EventsExchange, Key: "users.activated"}},
//		Retry:    []time.Duration{time.Second, 10 * time.Second, time.Minute},
//	}
//
// and add it here.
// SendWelcomeEmailQueue takes the users.activated events, for the welcome
// email (consumers.SendWelcomeEmail).
var SendWelcomeEmailQueue = amqpx.Queue{
	Name:     "shipwave-example.send-welcome-email",
	Bindings: []amqpx.Binding{{Exchange: EventsExchange, Key: "users.activated"}},
	Retry:    []time.Duration{time.Second, 10 * time.Second, time.Minute},
}

var queues = []amqpx.Queue{SendWelcomeEmailQueue}

// Topology declares the exchanges and queues of the app, the queues of
// queueType (RABBITMQ_QUEUE_TYPE). It runs on each connection to the broker,
// the first one and each reconnection (amqpx.WithSetup), so declare them as
// durable: an exchange or queue that exists with other arguments, or of
// another type, fails it.
func Topology(queueType amqpx.QueueType) amqpx.Setup {
	return func(ch *amqp.Channel) error {
		for _, exchange := range exchanges {
			if err := ch.ExchangeDeclare(exchange, amqp.ExchangeTopic, true, false, false, false, nil); err != nil {
				return fmt.Errorf("declare exchange %s: %w", exchange, err)
			}
		}
		for _, q := range queues {
			q.Type = queueType
			if err := amqpx.DeclareQueue(ch, q); err != nil {
				return err
			}
		}
		return nil
	}
}
