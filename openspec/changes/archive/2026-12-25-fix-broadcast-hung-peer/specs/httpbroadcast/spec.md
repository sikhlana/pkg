# Spec Delta

## MODIFIED Requirements

### Requirement: A broadcast succeeds when another peer accepts it

The sender's own address SHALL NOT count towards success: a broadcast SHALL succeed when another peer accepts it or no other peer exists, and SHALL otherwise fail naming each peer that didn't. Unless the broadcast was cancelled, every peer that didn't accept SHALL be counted, and the first failure of each peer's run of failures, ended by its next acceptance, SHALL be logged.

#### Scenario: Only the sender accepts
- **WHEN** the name resolves to A, B and C, A broadcasts, A's own server accepts and B and C refuse
- **THEN** the broadcast fails, naming B and C

#### Scenario: A single replica
- **WHEN** the name resolves only to the sender's own address
- **THEN** the broadcast succeeds

#### Scenario: A peer failing repeatedly
- **WHEN** one peer refuses three broadcasts in a row, then accepts one, then refuses again
- **THEN** four failures are counted and two are logged

## ADDED Requirements

### Requirement: A broadcast cut short keeps its peers' answers

A broadcast whose context ends before every peer has answered SHALL be judged by the answers that arrived, as any other is. When it fails, its error SHALL match the context's error as well as naming each peer that didn't accept. A peer that hadn't answered by a deadline SHALL count as one that didn't accept; a cancelled broadcast SHALL neither count nor log any peer, since the sender gave up, not the peer.

#### Scenario: One peer accepts and one hangs until the deadline
- **WHEN** B accepts a broadcast and C never answers before the broadcast's deadline
- **THEN** the broadcast succeeds, and C's failure is counted as a timeout and logged

#### Scenario: Every peer hangs until the deadline
- **WHEN** no peer answers before the broadcast's deadline
- **THEN** the broadcast fails with an error matching the deadline's and naming each peer, and each is counted

#### Scenario: Cancelled after a peer accepted
- **WHEN** B accepts a broadcast, C hasn't answered, and the broadcast is cancelled
- **THEN** the broadcast succeeds, and C is neither counted nor logged

#### Scenario: Cancelled before any peer accepted
- **WHEN** a heartbeat is being sent, no peer has answered, and its replica stops
- **THEN** the send fails with an error matching the cancellation and naming each peer, and no peer is counted or logged

#### Scenario: A single replica that doesn't answer itself
- **WHEN** the name resolves only to the sender's own address, and its own server never answers before the broadcast's deadline
- **THEN** the broadcast succeeds
