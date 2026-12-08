// Package amqpqueue is a queue connector that carries messages over RabbitMQ, on queues the operator provisions: each
// queue, its dead-letter queue and one retry queue per delay tier. Sends are confirmed and persistent; retries wait on
// the broker in a retry queue whose message lifetime returns them to their queue; dead letters move to the queue's
// DLQ with their reason. It declares nothing. Its Module registers the connector as amqp, for queue's mode to select.
package amqpqueue
