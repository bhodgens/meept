# 00T-offhost-gate (Go e2e gate leaf)

Write the failing hermetic e2e suite e2e/suites/remote-config (AGENTS.md: new feature tests in the hermetic e2e tier). Scenarios (all default flag off first):
1. flag off: non-loopback authenticated client GET/POST /api/v1/config/main -> 403; POST /api/v1/themes -> 403; loopback unchanged.
2. flags allow_remote_pairing=true + allow_remote_config=true: non-loopback client pairs (pair/exchange with code, pins cert), then GET/POST config/main -> 200, POST /themes -> 200; JSON5 validation errors still 400; .bak written.
3. allow_remote_config=true but auth disabled / unpaired client -> 403/401 (fail closed).
4. docs pin updated: main_config_handlers comment wording matches new rule.
Study an existing hermetic suite (e.g. e2e/suites/cluster-reclaim or pairing-related) for harness idioms; add the suite to e2e/manifest.json if the tier requires it. RED now; do not weaken existing unit pins (main_config_handlers_test.go:171,202,421; theme_handlers_test.go:165).
