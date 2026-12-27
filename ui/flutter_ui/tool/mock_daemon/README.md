# meept QA mock daemon

Reusable mock backend for Flutter GUI QA/UAT runs. Serves `mock_dataset.json`
over HTTPS + WebSocket with the wire shapes the GUI reads, no auth, no rate
limit, permissive CORS.

## Run

```sh
cd ui/flutter_ui
node tool/mock_daemon/server.mjs --port 18081
```

The server creates a self-signed certificate once in
`/Volumes/tmp/meept-mock-daemon` (override with `--cert-dir`). Launch Chrome
with `--ignore-certificate-errors` when pointing the web build at it, or add
the cert to the trust store.

Quick check:

```sh
curl -sk https://127.0.0.1:18081/api/v1/status
curl -sk https://127.0.0.1:18081/api/v1/sessions
```

## Dataset

`mock_dataset.json` is the single source of fixture data:

- sessions: `qa-chat-long` (420 generated messages via `message_templates`),
  `qa-chat-short` (6 explicit markdown/tool-call messages), `qa-chat-empty`,
  `qa-chat-voice` (archived)
- projects, project status, tasks + steps, plans, agents/roster, employees,
  skills, templates, prompts, attention, missions, pending changes, threads,
  queue/scheduler, memory/reflection/changes/calendar/activity
- config files (`client_json5`, `main_json5`, `models_json5`,
  `menubar_json5`, `orchestrator`)

Mutating routes update in-memory state only (PATCH/PUT config, session
create/rename/archive/delete, chat submit echo turn). `POST /__qa/reset`
restores the dataset from disk; `GET /__qa/state` dumps the mutable state.

## Wire shapes

The dataset stays terse for readability; the server adapts every response to
the canonical daemon wire shapes the Flutter models parse:

- task steps -> `description`/`state`/`result` from the dataset's
  `name`/`state`/`output`
- activity -> `{records:[{kind,at,summary,...}], total}` and
  `{by_agent, generated_at}` overview plus a findings fixture
- memory -> `{memory:{...}, relevance_score, source}` under `memories`
- reflection proposals -> `{type,target,change,justification,confidence,source,status}`
- calendar events -> Google-style `{summary, start:{dateTime}, end:{dateTime}}`
- queue stats -> `{ByState:{pending,claimed,processing,completed,failed}, DeadCount}`
- metrics live -> `active_agents`, `requests_per_sec`, `queue_depth`, job
  counts, `total_sessions`
- prompts -> `tier`/`source_path`/`modified` plus detail GET/PUT/DELETE and
  `/prompts/validate`
- branches include `is_current`; agents roster merges employees
- routes for `/search`, `/search/semantic`, `/executions`, `/executions/histogram`,
  `/skills/{slug}/execute`, `/memory/facts`, `/memory/review-queue`,
  `/prompts/{name}`, `/tasks/{id}` (GET/PUT), task actions, project checkout,
  journal revert, calendar create, reflection apply/skip

## Chat submit

`POST /api/v1/chat/submit` appends the user message, acknowledges the turn,
then after 220 ms broadcasts a `turn.terminal` frame over WS with
`reply: "mock reply to: <message>"`. That exercises the send ->
pending -> reply -> terminal path.

## Pointing the GUI at it

`make gui-web-run` compiles the API endpoint from `MEEPT_API_HOST` /
`MEEPT_API_PORT`. Build/serve a QA copy on another port so the normal dev
server on 59714 is untouched, e.g.:

```sh
cd ui/flutter_ui
flutter run -d web-server --web-port=59715 \
  --dart-define=MEEPT_API_HOST=localhost \
  --dart-define=MEEPT_API_PORT=18081 \
  --dart-define=MEEPT_WS_PATH=/ws \
  --dart-define=MEEPT_DEV_API_KEY=qa-mock-key
```

The GUI also reads a stored host from SharedPreferences; clear site data or
use a fresh browser profile so `localhost` / port 18081 is used.
