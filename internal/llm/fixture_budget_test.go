package llm_test

import "time"

// fixtureSpawnTimeout is the health-wait budget every runtime fixture in this
// package shares (RuntimeConfig.SpawnTimeout, consumed by
// HealthChecker.WaitForHealthy in StartAll).
//
// The budget is arithmetic, not taste. WaitForHealthy polls IsHealth() every
// 500ms, while the checker probes every HealthInterval and burns up to
// HealthTimeout per probe. With the fixtures' HealthInterval=100ms and
// HealthTimeout=1s, ONE starved probe costs ~1.1s and TWO cost ~2.2s, so the
// old 2s budget could not survive two consecutive probes that lost their
// scheduling slice to the rest of a -p 2 sweep (observed: StartAll returning
// "runtime llama-cpp:127.0.0.1:21760 did not become healthy: timeout" while
// the endpoint's fake server answered fine). The floor is
// 2 x (HealthInterval + HealthTimeout) with slack; 10s is that floor with
// room for a host under full-suite load.
//
// Every StartAll call site in this package expects SUCCESS against a healthy
// endpoint, so a larger budget can never flip an assertion — it only stops a
// slow slice from being reported as a product failure.
const fixtureSpawnTimeout = 10 * time.Second

// fixtureStartCtx bounds the ctx a fixture hands StartAll/StartProvider. It
// must EXCEED fixtureSpawnTimeout, otherwise the ctx — not the fixture's
// declared health budget — decides when the start gives up, and the failure
// surfaces as "context deadline exceeded" after 5s of a host-wide stall
// instead of the budget's own verdict. Stop/cleanup contexts stay short: the
// only thing they bound is a SIGTERM.
const fixtureStartCtx = 30 * time.Second
