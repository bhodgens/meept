package llm

import "time"

// fixtureSpawnTimeout is the health-wait budget the internal (white-box)
// runtime fixtures share (RuntimeConfig.SpawnTimeout, consumed by
// HealthChecker.WaitForHealthy in StartAll). See fixture_budget_test.go in the
// external test package for the arithmetic: the wait window must cover
// 2 x (HealthInterval + HealthTimeout), and these fixtures run with
// HealthInterval=100ms and HealthTimeout=1s, so the old 2s budget could not
// survive two consecutive probes starved by a -p 2 sweep.
//
// Every StartAll call site in this package expects SUCCESS against a healthy
// endpoint, so a larger budget can never flip an assertion.
const fixtureSpawnTimeout = 10 * time.Second

// fixtureStartCtx bounds the ctx a fixture hands StartAll/StartProvider; it
// must exceed fixtureSpawnTimeout so the fixture's declared health budget (not
// an accidental 5s ctx) decides when a start gives up.
const fixtureStartCtx = 30 * time.Second
