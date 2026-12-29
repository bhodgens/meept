package llm_test

import "time"

// fixtureSpawnTimeout is the health-wait budget every runtime fixture in this
// package shares (RuntimeConfig.SpawnTimeout, consumed by
// HealthChecker.WaitForHealthy in StartAll).
//
// The budget is arithmetic, not taste. WaitForHealthy charges the budget
// against the checker's COMPLETED probe cadence: one window in which the run
// goroutine under-delivers against its HealthInterval cadence is credited back
// to the deadline (stall tolerance), capped at twice the budget. So 10s is the
// NOMINAL budget and 20s is the worst-case wall time a fixture start can cost
// on a fully starved host — still well inside fixtureStartCtx below.
//
// The nominal number matters because a starved probe costs up to
// HealthInterval + HealthTimeout: with the fixtures' HealthInterval=100ms and
// HealthTimeout=1s, ONE starved probe costs ~1.1s, so the 10s budget buys ~9
// probes at a stall cadence before the stall credit (<= 2x) is all that is
// left. The old 2s budget could not survive two consecutive probes that lost
// their scheduling slice to the rest of a -p 2 sweep (observed: StartAll
// returning "runtime llama-cpp:127.0.0.1:21760 did not become healthy: timeout"
// while the endpoint's fake server answered fine).
//
// Every StartAll call site in this package expects SUCCESS against a healthy
// endpoint, so a larger budget can never flip an assertion — it only stops a
// slow slice from being reported as a product failure.
const fixtureSpawnTimeout = 10 * time.Second

// fixtureStartCtx bounds the ctx a fixture hands StartAll/StartProvider. It
// must EXCEED the wait's worst-case wall time (2x fixtureSpawnTimeout = 20s),
// otherwise the ctx — not the fixture's declared health budget — decides when
// the start gives up, and the failure surfaces as "context deadline exceeded"
// after 5s of a host-wide stall instead of the budget's own verdict.
// Stop/cleanup contexts stay short: the only thing they bound is a SIGTERM.
const fixtureStartCtx = 30 * time.Second
