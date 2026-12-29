package llm

import "time"

// fixtureSpawnTimeout is the health-wait budget the internal (white-box)
// runtime fixtures share (RuntimeConfig.SpawnTimeout, consumed by
// HealthChecker.WaitForHealthy in StartAll). See fixture_budget_test.go in the
// external test package for the arithmetic: the nominal budget must cover
// roughly 2 x (HealthInterval + HealthTimeout) of starved probes, and the wait
// credits visibly stalled probe windows up to 2x the budget, so the worst-case
// wall time here is 20s against a 30s fixtureStartCtx.
//
// Every StartAll call site in this package expects SUCCESS against a healthy
// endpoint, so a larger budget can never flip an assertion.
const fixtureSpawnTimeout = 10 * time.Second

// fixtureStartCtx bounds the ctx a fixture hands StartAll/StartProvider; it
// must exceed the wait's worst case (2 x fixtureSpawnTimeout) so the fixture's
// declared health budget (not an accidental 5s ctx) decides when a start gives
// up.
const fixtureStartCtx = 30 * time.Second
