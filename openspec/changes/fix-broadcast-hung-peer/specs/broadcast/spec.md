# Spec Delta

## ADDED Requirements

### Requirement: A heartbeat that can't be sent is abandoned

A heartbeat the backend hasn't finished sending within one heartbeat interval SHALL be abandoned, so a send that hangs delays neither the heartbeats after it nor the reporting of missed ones.

#### Scenario: Sends hang
- **WHEN** the backend stops answering, so that every send hangs and no heartbeat arrives for longer than the heartbeat timeout
- **THEN** the outage is logged once, and each interval it lasts past the timeout is counted

#### Scenario: Sends work again
- **WHEN** the backend answers again after hanging for longer than the heartbeat timeout
- **THEN** heartbeats go out again within an interval, and the heartbeat check passes

#### Scenario: Heartbeats arrive but their sends hang
- **WHEN** each heartbeat arrives back through the backend, but its send doesn't finish, as when one of several peers hangs
- **THEN** the heartbeat check keeps passing, and no missed heartbeat is logged or counted
