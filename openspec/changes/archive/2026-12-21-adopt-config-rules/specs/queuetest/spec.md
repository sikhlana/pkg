# Spec Delta

## MODIFIED Requirements

### Requirement: A hub links several apps

Apps registering the same hub's backend SHALL send to and receive from each other through the real queue core and its policy, and separate hubs SHALL NOT share messages.

#### Scenario: Two apps on one hub
- **WHEN** app A, which declares `orders` for sending, sends to `orders`, and app B on the same hub has a running worker with a handler on `orders`
- **THEN** B's handler is called with the message

#### Scenario: Separate hubs
- **WHEN** two tests each use their own hub
- **THEN** neither sees the other's messages
