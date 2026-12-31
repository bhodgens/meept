---
title: Wizard
---

# Wizard (interactive `meept setup`)

Status: Implemented.

## Overview

`internal/setup/wizard` is the interactive bubbletea v2 wizard behind
`meept setup` when no section is given, stdin is a terminal, and neither
`--non-interactive` nor `--json` is set. It is a thin UI over the setup
`Runner` (leaf 01): it builds `setup.Options` screen by screen, renders the
plan, applies on confirm, and shows the verify result. No engine logic lives
in the wizard.

Entry point:

```go
func Run(r setup.Runner, initial setup.Options, opts ...Option) (*setup.ApplyResult, error)
```

`WithCredentialSink(fn)` injects the callback that persists a provider api
key entered on the credential screen (`meept setup` passes
`llm.NewCredentialStore(env.Home()).Set`).

## Screens

In order, with back navigation (`esc`) on every screen after the first:

1. role - `local` | `server` | `client`.
2. model source - `local-llama` | `local-mlx` | `manual` | `cloud`, labelled
   from `setup.Catalog()` model names (with a `(recommended)` marker when the
   catalog marks one).
3. endpoint - manual source only: `base url` and `model id` text inputs, plus
   a transport choice: `openai-compatible (default)` | `anthropic-compatible`
   (sets `Options.API`; `openai` default, `anthropic` writes provider
   `api: "anthropic_messages"`). `esc` goes back.
4. provider - cloud only: cloud catalog entries (provider id, model names,
   env var).
5. credential - cloud and manual: masked api key input. The key is never
   rendered (only `*` per character), cleared from widget state before the
   sink runs, and shown as `***` in the plan summary. Leaving it blank keeps
   the catalog env var / stored credential path; for manual endpoints the key
   is optional (empty input = `noAuth: true`).
6. exposure - `loopback` default, `lan`, or "connect to a cloud instance at
   hosted.meept.dev" which sets `Cloud{Join: true, URL: setup.HostedURL}`.
7. service - server role only: user service (default), system service, or
   skip.
8. plan summary - built via `Runner.Plan` with a `building plan...` status
   line; lists every step and change, secret changes always render `***`;
   `enter` applies (or retries a failed plan), `esc` goes back.
9. apply - `applying plan...` status line while `Runner.Apply` runs.
10. verify - step results (failing step message is surfaced), verify checks,
    model probe, and overall `ok:`. `enter`/`q` finishes.

`ctrl+c` exits without applying before the confirm; after apply it just
exits and the result is returned.

## Test seam

`RenderScreenForTest(state RenderState) string` renders any screen without a
TTY. Screen constants (`ScreenRole`, `ScreenExposure`, `ScreenSummary`, ...)
and `RenderState` (options, plan, cursor, api key, result, verify, error)
are exported. `e2e/suites/setup-cli/wizard_render_test.go` asserts the
exposure screen names `hosted.meept.dev`, the summary masks secret changes,
and the credential screen masks a typed key.

## Observability

Wizard errors (plan build, apply, verify) are shown on screen and returned
from `Run` wrapped as `wizard: ...`. The non-interactive `meept setup` path
and its JSON envelope are unchanged.
