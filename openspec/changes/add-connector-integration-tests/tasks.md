# Tasks

## 1. Topology tests (first pull request)

- [ ] 1.1 Spike per design.md Decision 1 in `.scratch/`: a three-node Redis cluster created over container IPs; a three-node RabbitMQ 4.3 cluster with the cookie passed as Erlang args and hostnames matching aliases; RabbitMQ 4.1 with a `conf.d` consumer-timeout drop-in (checking the effective value, for example with `rabbitmqctl environment`, before timing anything) and the policy, measuring when the timeout fires and what the client sees; and each other unconfirmed item in design.md's Context (`reset` before `join_cluster` on 4.3, 4.1 with the `x-consumer-timeout` consumer argument, the `rabbitmqctl eval` fallback if the drop-in isn't read). Record a dated note per finding in design.md, amending any decision it contradicts. Verify each topology came up and each note names the command or setting that worked.
- [ ] 1.2 redisbroadcast: the cluster helper per Decision 2 and a test where an app publishing through node 1 reaches an app subscribed through node 2, and the one-node cluster test with both apps' clients in cluster mode. Skipped under `-short`. Bump `VERSION` a patch. Verify with `-race` three times and the verification chain.
- [ ] 1.3 httpbroadcast: the real-client test Provider, the IP-free certificate option and the TLS end-to-end test per Decision 3. Bump `VERSION` a patch. Verify with `-race` and the verification chain.
- [ ] 1.4 amqpqueue: generalise `startBroker` and add the cluster helper and the node-loss test per Decision 4. Skipped under `-short`. Verify with `-race` three times.
- [ ] 1.5 amqpqueue: the RabbitMQ 4.1 policy test and its control run per Decision 5. Skipped under `-short`. Bump `VERSION` a patch (once for 1.4 and 1.5). Verify with `-race` three times and the verification chain.
- [ ] 1.6 Run `make sweep`. If it fails, fix and repeat the touched modules' chains and this sweep until it passes.

## 2. Contract tests (second pull request, branched from main after the first merges)

- [ ] 2.1 redisbroadcast: the Publish-on-context-end test (a deadline and a cancellation, under `CLIENT PAUSE`) and the Close test per Decision 8, written first so the cancellation case fails; then the fix per Decision 9, updating Publish's doc comment. Skipped under `-short`. Bump `VERSION` a patch (a behaviour fix). Verify with `-race` three times and the verification chain.
- [ ] 2.2 amqpqueue: the Receive-on-context-end, prefetch-bound, concurrent-Receive and settle-after-Close tests per Decision 8. Skipped under `-short`. Bump `VERSION` a patch. Verify with `-race` three times and the verification chain.
- [ ] 2.3 queue: Memory's content-type assertion and its acknowledged-never-returns and settle-after-Close tests per Decision 8. Bump `VERSION` a patch. Verify with `-race` and the verification chain.
- [ ] 2.4 testing/broadcasttest: the Hub's Serve-on-context-end and closed-subscription tests per Decision 8. Bump `VERSION` a patch. Verify with `-race` and the verification chain.
- [ ] 2.5 If any test in 2.1 to 2.4 found a contract violation, fix it in its module per Decision 6, add a dated note to design.md, and rerun that module's verification chain.
- [ ] 2.6 Run `make sweep`. If it fails, fix and repeat the touched modules' chains and this sweep until it passes.
