# Spec Delta

## ADDED Requirements

### Requirement: A delivery settled after its receiver closed fails as lease-lost

Settling a delivery after its queue's receiving has closed SHALL fail with an error matching the queue module's lease-lost error, SHALL publish no copy of the message, and the message SHALL be delivered again to the queue's next receiver, counted as the broker's redelivery after a lost connection.

#### Scenario: A handler settles after the worker gave up on it
- **WHEN** a receiver holding an unsettled delivery closes and the delivery is then acknowledged, retried, released or dead-lettered
- **THEN** the settlement fails with the lease-lost error, the dead-letter queue stays empty, and the next receiver on the queue receives the message as its next attempt
