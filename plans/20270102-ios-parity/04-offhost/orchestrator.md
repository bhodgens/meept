# Branch 04-offhost - Orchestrator

Parent: ../master.md. Contract C7.

## Leaves

| Leaf | Status | Iters | Notes |
|------|--------|-------|-------|
| 00T-offhost-gate | TESTS_VALIDATED | 1 | suite compiles; 02 + 04 RED, 01 + 03 green baselines |
| 01-offhost-config-gate | PENDING | 0 | allow_remote_config field + gate helper + 4 sites + wiring + docs |
| 02-flutter-offhost-copy | PENDING | 0 | error/hint copy in settings_daemon_sections + users_panel |
| 03-multiuser-pairing | PENDING | 0 | off-host pairing when AuthStore != nil |

## Gate pins (dated 2027-01-02; frozen gate file)

- e2e/suites/remote-config/remote_config_test.go + manifest rows remote-config-01..04.
- Non-loopback peer technique: 0.0.0.0 bind rewrite + nonLoopbackIPv4() + https://<lanIP>:<port> (setup-api idiom); pairing code read from daemon log; cert_sha256 pinned from live TLS leaf.
- Scenario 04 pins BOTH main_config_handlers.go comment wording AND docs/reference/http-api.md GET/POST config/main rows mentioning allow_remote_config (keep "loopback").
- Scenario 03 fail-closed (auth disabled + flag on -> 403; unpaired remote with require_auth -> 401; pair/status+exchange 403 when allow_remote_pairing off) is a regression guard.

## Design (from audit 2027-01-01)

Gate sites today: GET/POST /api/v1/config/main (main_config_handlers.go:69,100), POST /api/v1/themes (theme_handlers.go:43), all via isLoopbackRequest (main_config_handlers.go:145-158). Users panel has NO /api/v1/users routes (CLI-only); its only network call is getMainConfig, so unblocking config/main unblocks the users awareness panel.
Multi-user gap: /api/v1/pair/* only wired when RequireAuth && len(APIKeys)==0 && AuthStore==nil (daemon.go:2076-2077); setup/pair/exchange is loopback-only (setup_pairing.go:326).
