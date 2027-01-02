# Branch 04-offhost - Orchestrator

Parent: ../master.md. Contract C7.

## Leaves

| Leaf | Status | Iters | Notes |
|------|--------|-------|-------|
| 00T-offhost-gate | PENDING | 0 | Go e2e suite remote-config (RED) |
| 01-offhost-config-gate | PENDING | 0 | allow_remote_config field + gate helper + 4 sites + wiring + docs |
| 02-flutter-offhost-copy | PENDING | 0 | error/hint copy in settings_daemon_sections + users_panel |
| 03-multiuser-pairing | PENDING | 0 | off-host pairing when AuthStore != nil |

## Design (from audit 2027-01-01)

Gate sites today: GET/POST /api/v1/config/main (main_config_handlers.go:69,100), POST /api/v1/themes (theme_handlers.go:43), all via isLoopbackRequest (main_config_handlers.go:145-158). Users panel has NO /api/v1/users routes (CLI-only); its only network call is getMainConfig, so unblocking config/main unblocks the users awareness panel.
Multi-user gap: /api/v1/pair/* only wired when RequireAuth && len(APIKeys)==0 && AuthStore==nil (daemon.go:2076-2077); setup/pair/exchange is loopback-only (setup_pairing.go:326).
