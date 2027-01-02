# 03-multiuser-pairing (C7 extension)

Own: internal/comm/http/setup_pairing.go (:295-299 plane check, :326 loopback exchange), internal/daemon/daemon.go (:2073-2107 pair wiring), related tests.
Goal: off-host pairing works in multi-user (AuthStore != nil) installs when allow_remote_pairing=true: route setup pair code/exchange through the pairing allow-request predicate (pairing.go:121-129,272,291) instead of unconditional loopback; /api/v1/pair/* or equivalent exposed for AuthStore installs; device keys minted/revoked off-host (revoke path setup_pairing.go:543 must drop associated pairing state). Fail closed when flag off. Keep single-use codes, cert_sha256 in exchange, rate limiting.
Gate: extend e2e/suites/remote-config with a multi-user scenario (auth store on, pairing flag on, remote pair succeeds; flag off -> 403/401; code reuse rejected).
Verify: go test ./internal/comm/http/... ; go test -tags e2e -count=1 ./e2e/suites/remote-config/ ; make graphs-check; make docs-check.
