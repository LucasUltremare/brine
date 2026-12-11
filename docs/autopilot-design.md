# Autopilot: plan, digest and undo — design

Date: 2026-12-11. Status: **proposal, not built**. Mockups: [design/autopilot.html](design/autopilot.html),
[design/phone-autopilot.html](design/phone-autopilot.html). Builds on the autonomy modes
from [phase-4-results.md](phase-4-results.md) (`internal/orch/gate.go`).

## What the mockup asks for

1. **Plan**: a titled list of steps ("Billing revamp, 3 / 7"), each with its session and a
   state (done, in progress for 1 h 48 m, needs you, not started). You can paste or edit it.
2. **While you were away**: since autopilot started, counts (prompts answered, sessions
   finished, restarts, needs you) and an activity list ("07:38 Answered api-1: Allow · Edit
   billing.test.ts · per plan step 4 — Undo").
3. **Undo** on an automatic answer to a CLI prompt.
4. **Run window**: running for 8 h 32 m, until you stop it; **Stop autopilot** (sessions keep
   running, Brine goes back to Assist).
5. **Usage limit**: at 100 %, pause everything and resume when it resets.

Today Autopilot is only a mode: the gate stops asking except for the hard limits, and the
Brine agent drives sessions by reading screens and typing (`read_output`, `send_input`).
There is no plan, no record of what counted as an "answer", and nothing to undo.

## Proposal

### 1. Plan (stored by Brine, written by the agent or by you)

- Store: `plans` (id, title, created, active) and `plan_steps` (plan, position, text,
  session, state `todo | doing | blocked | done`, note, updated). One active plan at a time.
- New MCP tools for the agent: `get_plan`, `set_plan(title, steps[])`,
  `update_step(step, state, session?, note?)`.
- API and UI: the Plan panel from the mockup; Paste turns lines into steps; Edit renames,
  reorders, adds and removes steps.
- The agent's own system prompt tells it to keep the plan current and to name the step in
  what it does.
- Gate: reading is free. `update_step` is free in Assist and Autopilot. `set_plan`
  (replacing the whole plan) asks in Ask and Assist, and is free in Autopilot; see question B.

### 2. Activity and digest (from the audit log)

- Autopilot start time is stored (`agent.autopilot_since`); Stop autopilot sets the mode to
  Assist and closes the window.
- The audit log already records every tool call. Each entry gets an optional `kind`
  (`answer`, `restart`, `publish`, `plan`) and `step`. A `send_input` to a session whose
  attention was `waiting` is recorded as an **answer**, with the prompt's first line taken
  from the screen.
- The digest is a query over the window: counts by kind, sessions that went to `done`,
  pending approvals ("needs you"), and the list with Undo where it applies.
- The prompt line comes from a container's screen, so it is untrusted: it is cut to one
  printable line of at most 120 characters and shown as text. It never goes into push
  notifications; those keep carrying only the session name and a link.

### 3. Undo: what it can honestly do

An answered prompt has already run: "Allow · run migrations" cannot be taken back. What
Brine can restore is the **files in the session's workspace**.

- Before Brine sends an answer in Autopilot, it takes a **checkpoint** inside the session's
  container (`git stash create` plus the current HEAD, run with `Backend.Exec` and never with
  host git). The checkpoint's id goes on the audit entry.
- **Undo** presses Escape in the CLI (interrupts it), then restores the workspace to the
  checkpoint inside the container, records an `undo` audit entry, and tells the agent.
- The UI says what Undo does: "Puts the session's files back as they were before this
  answer. Commands that already ran (installs, network calls) are not undone."
- Undo is offered only for the latest answer in a session (older ones would throw away later
  work) and only while the session is running. View-only devices never see it.

### 4. Hard limits (unchanged)

Always ask, in every mode: `host_exec`, pushing to the default branch (unless the project
allows it), force pushes, permanent deletion. The mockup's "needs you: host database" step is
exactly this: it shows as **blocked** in the plan, with the approval card.

### 5. Usage limit pause and resume (later)

Brine has no reliable usage number for the CLIs' subscriptions. A first version could watch
the sessions' screens for each CLI's "limit reached" message, pause, and retry at the time
the message gives. That depends on the CLIs' wording, so it is left for after 1 to 3.

## Build order

1. Plan: store, MCP tools, API, Plan panel, gate rules, tests.
2. Digest: audit kinds, the answer detection, the "While you were away" card, Stop autopilot.
3. Checkpoints and Undo.
4. Usage pause and resume (separate proposal).

Each step ships on its own, with Go tests (gate, store, MCP tools, untrusted text) and
vitest tests for the UI logic.

## Questions for the owner

- **A. Undo:** is "restore the files, not the effects" acceptable? The alternative is to
  drop Undo and show only the activity.
- **B. Who sets the plan:** may the agent replace the whole plan on its own in Autopilot
  (proposed), or does a new plan always need your approval?
- **C. Answers outside Autopilot:** should answers in Assist also be recorded, with
  checkpoints and Undo (proposed: recorded, but no checkpoint)?
