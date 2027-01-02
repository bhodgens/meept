# Branch 04-offhost - Orchestrator

Parent: ../master.md. Contract C7.

## Leaves

| Leaf | Status | Iters | Notes |
|------|--------|-------|-------|
| 00T-offhost-gate | TESTS_VALIDATED | 1 | suite compiles; 02 + 04 RED, 01 + 03 green baselines |
| 01-offhost-config-gate | REVIEWED | 1 | http/config ok; remote-config e2e 23.9s ok; graphs+docs check 0 |
| 02-flutter-offhost-copy | REVIEWED | 1 | settings+users 403 hint tests 17/17; settings_qa 35/35 |
| 03-multiuser-pairing | REVIEWED | 1 | unit+e2e remote-config 05/06 green; graphs/docs/build 0 |

## Wave C progress (dated 2027-01-02)

03-multiuser-pairing committed: shared pairingRequestAllowed predicate; setup/pair/code+exchange remote gate under allow_remote_pairing (setup pair surface is the multi-user equivalent; legacy /api/v1/pair/* stays single-user only); exchange adds top-level cert_sha256; daemon wiring + one startup warning; revoke drops pairing state (pinned); e2e remote-config-05/06 + unit pairing_gate_remote_test.go; docs + graphs + llms-readme regenerated. Branch 04-offhost leaves all committed.

## Gate pins (dated 2027-01-02; frozen gate file)

- e2e/suites/remote-config/remote_config_test.go + manifest rows remote-config-01..04.
- Non-loopback peer technique: 0.0.0.0 bind rewrite + nonLoopbackIPv4() + https://<lanIP>:<port> (setup-api idiom); pairing code read from daemon log; cert_sha256 pinned from live TLS leaf.
- Scenario 04 pins BOTH main_config_handlers.go comment wording AND docs/reference/http-api.md GET/POST config/main rows mentioning allow_remote_config (keep "loopback").
- Scenario 03 fail-closed (auth disabled + flag on -> 403; unpaired remote with require_auth -> 401; pair/status+exchange 403 when allow_remote_pairing off) is a regression guard.

## Design (from audit 2027-01-01)

Gate sites today: GET/POST /api/v1/config/main (main_config_handlers.go:69,100), POST /api/v1/themes (theme_handlers.go:43), all via isLoopbackRequest (main_config_handlers.go:145-158). Users panel has NO /api/v1/users routes (CLI-only); its only network call is getMainConfig, so unblocking config/main unblocks the users awareness panel.
Multi-user gap: /api/v1/pair/* only wired when RequireAuth && len(APIKeys)==0 && AuthStore==nil (daemon.go:2076-2077); setup/pair/exchange is loopback-only (setup_pairing.go:326).

## Closeout (2027-01-02)

Branch 04-offhost COMPLETE. Gate + 3 leaves committed; go unit + remote-config e2e (01-06) + manifest + graphs/docs/build green.
