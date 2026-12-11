# Tasks: send it, come back to review (v0.2)

Status: planned. This is the build plan for Brine 0.2.

Today the unit of Brine is a **session**: a terminal with a CLI in it, which you watch.
0.2 adds the **task**: a request with a beginning and an end. You write what you want
(from the phone too) and leave. Brine runs it in a sealed session, and the task comes back
as a summary and a readable diff, with three buttons: **Approve** (a pull request, by
default), **Ask for changes**, **Discard**. Live sessions stay exactly as they are.

## What already exists, and is reused

| Need                                            | Already in Brine                                                                                      |
| ----------------------------------------------- | ----------------------------------------------------------------------------------------------------- |
| A sealed place to work                          | `session.Manager.Create` (own container and clone, `--full` for unattended CLIs)                      |
| Knowing when the CLI finished or asks something | attention states from the CLIs' hooks: `working`, `waiting`, `done` (`internal/session/attention.go`) |
| Sending the prompt and follow-ups               | the same path as the `send_input` MCP tool                                                            |
| What changed                                    | `Manager.Changes` (counts only, computed inside the session's container)                              |
| Publishing                                      | `orch.Publisher.Plan`, `Push`, `OpenPR`; `Manager.PRDraft`                                            |
| Undo                                            | checkpoints (`internal/session/checkpoint.go`)                                                        |
| Session cap                                     | `MaxActive` in the manager                                                                            |
| Push notifications                              | `internal/notify` (turns events into Web Push)                                                        |
| An audit trail                                  | `internal/orch` audit log                                                                             |

## Model

New table `tasks` (one migration, appended to `internal/store/store.go`'s list):

```
id, project_id, title, prompt, cli,
status        queued | running | needs_you | review | approved | discarded | failed
session_id    the session that runs it (empty while queued)
timeout_min   default 60
pr_url, summary, error,
created_at, started_at, finished_at, updated_at
```

`title` defaults to the prompt's first line, cut to 80 characters.

## Lifecycle

```
queued ──(a session slot frees up)──▶ running ──(CLI finishes its turn)──▶ review
                                        │  ▲                                  │
                       asks permission, │  │ Ask for changes                  ├─ Approve ─▶ approved (PR opened)
                       or times out     ▼  │                                  └─ Discard ─▶ discarded (session trashed)
                                      needs_you
any step that fails ─▶ failed (error kept, session left for a look)
```

- **Scheduler** (new package `internal/tasks`): a loop in the daemon. While active
  sessions are under the cap, it takes the oldest queued task, creates a session
  (`CreatedBy: "task"`, full access, `WaitReady`), sends the task's prompt with a short
  preamble, and marks it running. It never starts two tasks in the same session.
- **The preamble** (in English, kept in one constant) tells the CLI: work only in
  /workspace, commit your work with clear messages, and end by writing a short summary to
  `.brine/summary.md` (what was done, what was left out, anything uncertain). That file is
  read for the review and never committed (`.brine/` goes in the clone's
  `.git/info/exclude`).
- **Done**: the CLI's attention goes to `done` after having been `working` → status
  `review`. `waiting` (a permission question) → `needs_you`. Past `timeout_min` →
  `needs_you` with "timed out".
- **Ask for changes** sends the user's text to the same session and goes back to
  `running`.
- **Approve**: inside the session's container, commit anything left uncommitted (message:
  the task title), then `Publisher.Push` and, by default, `OpenPR` with `PRDraft`'s title
  and the summary as the body. A per-project setting, **Push straight to the default
  branch** (off by default), pushes to the default branch instead of opening a PR. The PR
  URL is kept on the task.
- **Discard** trashes the session (the existing trash, so it can be restored).
- A daemon restart picks queued and running tasks back up from the store.

## Review: the diff

`GET /api/v1/tasks/{id}/diff` returns the files changed against the session's base (the
same base `Changes` uses), with unified hunks, untracked files included. Computed by a
script in the session's own container, like `changesScript`: never host git in a session
clone. Limits: 300 files, 1 MiB of diff in total; past that a file shows as "too large,
open the session". Binary files are listed, not shown.

## API and MCP

- `GET /api/v1/tasks`, `POST /api/v1/tasks` (project, prompt, cli?, timeout_min?),
  `GET /api/v1/tasks/{id}`, `GET /api/v1/tasks/{id}/diff`,
  `POST /api/v1/tasks/{id}/approve`, `/changes` (text), `/discard`.
- Events `task.changed` on the event hub, so every open UI updates live.
- MCP tools `queue_task` and `list_tasks`, so Ask Brine can queue work too ("queue these
  five"). They go through the existing gate (autonomy and approvals).
- Push notifications: "ready for review" and "needs you", carrying the task title and a
  link only, never code or terminal output (the same rule as today's pushes).

## UI (mobile first, the current look)

- **Tasks** page, an inbox in four groups: Needs you, Ready for review, Running and
  queued, Done (last 7 days). A count badge in the sidebar.
- **New task** sheet: project, prompt (multi-line), CLI (the default from settings), time
  limit. Reachable from the Tasks page and from a project.
- **Review** screen: title, status, duration, the summary, then the files (collapsed,
  +/− counts), each expanding to its diff with added and removed lines coloured, and
  three buttons fixed at the bottom on a phone: Approve, Ask for changes, Discard. A link
  opens the live session for anyone who wants to look or take over.
- Project settings: the **Push straight to the default branch** switch, with a line
  saying a pull request is safer.

## Out of scope for 0.2

Cost per task, memory, handing a task to another CLI at the usage limit, agent races and
pipelines, GitHub issues as tasks, several users. They come later.

## Tests

- Store: the migration; task create, list, transitions; an illegal transition is refused.
- Scheduler, with a fake backend: respects the cap; a queued task starts when a slot
  frees; `done` → review; `waiting` → needs_you; timeout; daemon restart resumes.
- Diff: parsing of the container script's output, the size limits, binary files.
- Approve: commits leftovers; PR by default; direct push only with the project setting.
- API: every route, bad input (unknown project, empty prompt) refused.
- UI (vitest): the inbox groups, the review screen's buttons per status.
- `scripts/check.sh`-level checks stay green: prettier, eslint, tsc, vitest, gofmt,
  `go vet`, `go test ./...`.

## Done when

1. A task written on the phone runs with nobody watching and comes back as "ready for
   review" with a push notification.
2. The review screen shows the summary and a readable diff on a phone.
3. Approve opens a pull request on GitHub with the summary as its body.
4. Ask for changes continues the same session, and the task comes back to review.
5. Ten queued tasks with a cap of three never run more than three at once.
6. With no tasks, Brine behaves exactly as before.
