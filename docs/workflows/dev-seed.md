# dev seed: populate a scratch home from the mock dataset

`meept dev seed` loads the GUI QA mock dataset
(`ui/flutter_ui/tool/mock_daemon/mock_dataset.json`) into the real meept
SQLite stores of the home selected by `MEEPT_HOME`. Use it to test-drive the
daemon, the TUI, or the GUI against realistic rows without the Node mock
daemon.

## Quick start

```sh
MEEPT_HOME=$HOME/.meept-mock make config-bootstrap   # once: config templates
MEEPT_HOME=$HOME/.meept-mock meept dev seed --json    # seed all sections
MEEPT_HOME=$HOME/.meept-mock meept session list       # read it back
```

`--dataset PATH` overrides the dataset file. The default path is found by
walking up from the working directory to
`ui/flutter_ui/tool/mock_daemon/mock_dataset.json`.

The command refuses to write the default `~/.meept` home unless `--force` is
passed, so a forgotten `MEEPT_HOME` cannot pollute the real install.

## Sections

Seeded through the real store APIs (each store's own `migrate()` creates the
tables):

| Section | Store / target | Notes |
|---|---|---|
| `projects` | `projects.db` (`project.NewStore`) | dataset `projects` |
| `employees` | `bots.db`, `employees/constitutions.db`, `employees/goals.db` | dataset `employees` + `employee_goals` |
| `tasks` | `tasks.db` (`task.NewStore`) | dataset `tasks` + `task_steps`; `in_progress` maps to the store's `executing` state |
| `plans` | `plans.db` (`plan.NewSQLiteStore`) | dataset `plans`; `in_progress` maps to `executing` |
| `queue_jobs` | `queue.db` (`queue.NewStore`) | dataset `queue_jobs` |
| `scheduler_jobs` | `scheduler_jobs.db` (`scheduler.NewStore`) | dataset `scheduler_jobs`, seeded as reminder jobs |
| `memory` | `memory_facts.db` (`memory.NewFactStore`) | dataset `memory` |
| `agents` | `<home>/agents/<id>/AGENT.md` | file-based roster definitions |
| `skills` | `<home>/skills/<slug>/SKILL.md` | file-based skill definitions |
| `sessions` | `sessions.db` (`session.ImportSession`) | built as meept-session-v1 documents; binding validation runs (projects/employees/goals must already exist, which is why sessions seed last) |

`--only a,b,c` restricts the run to the named sections (valid names are the
table rows). The report prints `not-selected` for the rest.

Dataset keys with no local store (`threads`, `attention`, `missions`,
`proposals`, `prompts`, `config`, ...) are reported as `skipped` with the
reason, so every key in the file appears in the output.

## Idempotency

Dataset rows keep their stable ids. A section checks for the row before it
writes: a second run reports `already-present` with `created=0`. Sessions use
the import policy `new`, which skips a source session id that was already
imported.

## Behaviour notes

- A running daemon claims seeded `queue_jobs` as live work; the fixture jobs
  carry no prompt and fail/retry in the log. Seed with
  `--only projects,employees,tasks,plans,scheduler_jobs,memory,agents,skills,sessions`
  to keep the fixture static, or stop the daemon first.
- The `agents` and `skills` sections write files under the home, not SQLite
  rows; `skills.db` only tracks usage.
- `meept dev seed` writes offline (direct SQLite through the stores); do not
  run it while a daemon holds the same home open.
