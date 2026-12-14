# Memory: Brine remembers what your sessions did (v0.3)

Status: planned. This is the build plan for Brine 0.3. It builds on the task design
(`docs/tasks-design.md`, 0.2) but depends only on its design, not on its code: the one
place it touches tasks (writing a memory from a finished task) is a small hook that is
simply absent if tasks are absent.

Today every session starts from nothing, and so does the orchestrator. The build error
you fixed two weeks ago in one project, and the decision about auth you made last month,
live only in terminals that are long gone. 0.3 adds **memory**: short notes about what
was done, decided and fixed, kept per project, connected to each other, and searchable by
every CLI (Claude Code, Codex, Gemini) and by the orchestrator through the Brine MCP. It
lives in a file on the user's machine. Nothing leaves it.

Memory is **associative**: a note is not only found by its words, it is connected to the
notes about the same project, the same file, the same error, the same moment. Ask about
one build error and you also get the session that fixed it.

## Fixed constraints

- **The daemon never calls an LLM API with the user's token.** Brine does not summarize
  anything itself. Summaries and notes are written by an agent (the orchestrator, or the
  CLI in a session) and arrive through an MCP tool. The daemon only stores, indexes,
  connects and retrieves.
- **Offline.** No cloud service is required for any part of this. Search is local.
- **Off by config, and off means unchanged.** One switch, `memory.enabled`. When it is
  off, no memory database is opened or created, no memory MCP tool is listed, no route
  answers, no hook runs, no UI entry shows. Brine behaves exactly as in 0.2, and every
  existing test passes unmodified.
- **Private by construction.** What cannot be stored (secrets, below) is stripped before
  it reaches the disk, not hidden afterwards.

## What already exists, and is reused

| Need                                      | Already in Brine                                                                                            |
| ----------------------------------------- | ----------------------------------------------------------------------------------------------------------- |
| An embedded database, migrations, WAL     | `internal/store` on `modernc.org/sqlite` (pure Go, no cgo), `PRAGMA user_version` migration list            |
| Where data lives                          | `paths.DataDir()`; `paths.DB` is `brine.db` (memory gets a sibling file, see below)                         |
| Projects, sessions and their ids          | `store.Project`, `store.Session` (a note links to them by id)                                               |
| An agent-facing tool surface              | the orchestrator MCP in `internal/orch` (`tools.go`, `mcp.go`), with the gate (`gate.go`) and the audit log |
| Reaching the CLIs inside sessions         | the same MCP is how every session's CLI talks to Brine; the memory tools are added to that one list         |
| Knowing when a turn or a session finished | attention states (`internal/session/attention.go`) and the event hub (`internal/events`)                    |
| What a session did                        | `Manager.Screen`, `Manager.Changes`, the session's branch and commits, checkpoints                          |
| The finished-task summary                 | `.brine/summary.md` and `tasks.summary` from 0.2                                                            |
| Per-project settings and the settings API | `store.Setting` / `SetSetting`, `internal/api/settings.go`, `ProjectRule` in `internal/orch/gate.go`        |
| Encrypted secrets the user gave Brine     | `internal/vault` and the `secrets` table (their plaintext values feed the redactor, see "Never stored")     |
| Live UI updates                           | the event hub, as for `task.changed`                                                                        |

**What does not exist: a redaction module.** The code seals secrets in the vault and
passes them to containers, but nothing scans text for secrets before it is stored or
shown. 0.3 adds one, `internal/redact`, because memory cannot be trusted without it. It
is a small standalone package that other features can use later.

## What is remembered, and where

### Where

A separate database file, `memory.db`, next to `brine.db` in the data directory
(`paths.Memory(dataDir)`). Reasons:

- Forgetting is a file operation we can prove (see "Forgetting"): all memory can be
  checkpointed, vacuumed, or deleted without touching sessions, tokens or devices.
- Turning memory off creates nothing and leaves `brine.db` byte-for-byte as before.
- A user can back it up, inspect it with any SQLite tool, or delete it by hand.

It has its own small migration list in a new package `internal/memory`, with the same
`user_version` mechanism as `internal/store`. It is opened with WAL, `foreign_keys(1)`,
`busy_timeout`, and `secure_delete=ON` (so deleted content is overwritten in the pages).
The file is created with mode 0600 inside the data directory, which is already owner-only.

### What

Everything is a **memory**: a short piece of text with a kind, a project, and links.
Nothing is copied wholesale (no terminal logs, no diffs): memory holds what an agent or
the user chose to say, in a few sentences.

Kinds (a closed list, so the UI and search stay simple):

| Kind       | Meaning                                                     | Example                                                            |
| ---------- | ----------------------------------------------------------- | ------------------------------------------------------------------ |
| `decision` | A choice that was made, with the reason                     | "Auth: sessions in cookies, not JWT, because we need revocation."  |
| `fix`      | A problem and what solved it                                | "Build fails with `undefined: foo` after bumping X; pin X to 1.4." |
| `fact`     | Something true about the project that is not obvious        | "Integration tests need the `db` service up first."                |
| `task`     | What a finished task did (written from the task, see below) | "Added rate limiting to the login route. Left out the admin API."  |
| `note`     | Anything else the user or an agent wants kept               | "Ask Sam before touching the billing export."                      |

A memory has a **project** (required except for `note`, which may be global, project
empty), an optional **session** (where it came from) and optional **task**, the **author**
(`agent:<cli>`, `orchestrator`, `user`, `task`), and when it was written and last used.

## Model

New file `internal/memory/memory.go`, its own migrations. Tables:

```
memories
  id            text primary key (random, same style as other ids)
  project_id    text not null     -- projects.id in brine.db; '' for a global note
  project_name  text not null     -- copied, so a memory is readable even if the project is gone
  kind          text not null     -- decision | fix | fact | task | note
  body          text not null     -- redacted, at most 2000 characters
  author        text not null     -- user | orchestrator | agent:claude | agent:codex | agent:gemini | task
  session_id    text not null default ''   -- brine.db sessions.id, may be gone later; kept as a label
  session_name  text not null default ''
  task_id       text not null default ''
  error_sig     text not null default ''   -- normalized error signature, see below ('' if none)
  files         text not null default ''   -- the project-relative paths it mentions, newline separated
  pinned        integer not null default 0 -- pinned memories never decay and are always in the brief
  created_at, updated_at, last_used_at   integer (unix ms)
  use_count     integer not null default 0

memory_fts       -- FTS5 over (body, files, session_name), content='memories', porter unicode61
                 -- kept in step by triggers

edges
  a, b          text not null  -- memory ids, stored with a < b: an edge is undirected
  kind          text not null  -- project | file | error | time | link
  weight        real not null  -- 0..1
  updated_at    integer not null
  primary key (a, b, kind)
```

`modernc.org/sqlite` includes FTS5, so text search needs no new dependency and no cgo.

### Edges: how things get connected

Edges are made when a memory is written, in the same transaction, never by a background
model:

- **project**: not stored as edges (it would be quadratic). A shared `project_id` is
  looked up directly. It is the loosest connection and ranks lowest.
- **file**: another memory in the same project lists the same path. Weight 0.6.
- **error**: another memory, in any project, has the same `error_sig`. Weight 0.9. This
  is what finds "this build error appeared in project X two weeks ago".
- **time**: another memory in the same project within 30 minutes. Weight 0.3. Capped
  at the 3 nearest, so a busy hour does not make a hairball.
- **link**: the writer named it (`links` in `memory_write`, or "link to..." in the UI).
  Weight 1.0.

**Error signature.** `memory.ErrorSig(text)` takes the first line that looks like an
error and normalizes it so the same error at two different times, paths and machines gives
the same string: lowercase; paths, hex numbers, uuids, line:column numbers, durations,
quoted names of temp files and versions cut or replaced by placeholders; whitespace
collapsed; cut at 200 characters; then a short hash is kept next to the readable form.
Two signatures are the same if the strings are equal. The agent may pass an `error` text
with `memory_write`; the daemon computes the signature, so every CLI gets the same one.
A signature is computed after redaction.

**Decay and use.** Retrieval strength is computed when searching, not stored:

```
strength(edge) = weight * 0.5 ^ (age_days / half_life)       half_life = 90 days
```

where age is counted from the edge's `updated_at`. An edge's `updated_at` is bumped, and
its `weight` moved a fifth of the way to 1.0, whenever a search result is **used**, that
is, whenever a memory is read in full with `memory_related`, injected into a session
brief, or opened and kept by the user. Memories do the same through `last_used_at` and
`use_count`. Pinned memories do not decay. Nothing is deleted by decay: weak edges and
old memories only rank lower. (A weekly cleanup may drop edges whose strength is below
0.02 and that are not `link` edges; the memories stay.)

## How a memory is written

Three ways, one function, `memory.Write`, which always runs redaction first.

1. **By an agent, through MCP.** `memory_write(note, ...)`. The CLI in a session or the
   orchestrator calls it when it learns something worth keeping. It is how the cross-CLI
   promise is kept: Claude Code writes, Codex finds it. The daemon fills in the author
   from the calling session (known from the MCP connection), the project from that
   session, and the files from the note's text and optional `files`.
2. **By the user.** In the UI: **Add a memory** on the Memory page or on a session. The
   kind, the project and the text, and optional links. The author is `user`. A user
   memory is never rewritten or merged by anything.
3. **From a finished task (0.2 tasks).** When a task reaches `review`, the daemon does
   **not** summarize it. It writes a `task` memory from what already exists: the task
   title and the CLI's own `.brine/summary.md`, redacted and cut to the size limit, with
   the session and task ids and the files from `Manager.Changes`. If the orchestrator is
   watching, it may later improve this with `memory_write` and `links`. When the user
   discards the task, the memory is removed with it, because the work is not kept. This
   hook is a few lines in the tasks package that calls `memory.Write` only if memory is
   on; the memory package never imports the tasks package.

In all three, the daemon:

1. Cuts the text to the size limit (an overlong note is refused for agents, so they write
   a better one; for the task hook it is cut).
2. **Redacts** the text, the `error` and the file list (next section).
3. Computes `error_sig`, extracts file paths, builds edges, writes the memory, the FTS
   row and the edges in one transaction.
4. Writes an audit entry (`memory.write`, who, which project; never the text).
5. Emits `memory.changed` on the event hub.

**Duplicates.** If an agent writes a note whose normalized body equals an existing
memory in the same project, nothing new is stored: the existing one is touched
(`updated_at`, `use_count`) and its id returned. Near-duplicates are left alone: the user
can merge or delete them in the UI. This is the simple option; fuzzy merging is not worth
the surprise.

**Who may write.** Memory writes are `RiskRead` for the gate (they never ask, they cannot
hurt anything) but are limited: 30 writes per hour per session, so a looping agent cannot
fill the file. Over the limit, the tool returns an error saying so.

## Never stored: secrets

Memory is a place where a pasted token would live for years, be searchable, and be
handed to other CLIs. So the rule is strict: **a secret is removed before the text is
written, in the daemon, whatever the writer.** An agent's good manners are not the
control.

### The redaction module

New package `internal/redact`, with one entry point:

```go
// Redact returns text with secrets replaced by a marker, and how many it replaced.
func (r *Redactor) Redact(text string) (clean string, n int)
```

It is pure Go, offline, with no dependencies. It removes:

- **Known secrets, by value.** The redactor is built with the plaintext of every secret
  Brine itself holds (the vault's secrets, the tokens it passes into containers, the
  GitHub sign-in, device tokens), and replaces any occurrence of those exact values, even
  inside other text. Values shorter than 8 characters are matched only as whole words
  (to avoid wrecking ordinary text). The list is refreshed when secrets change. It is held
  in memory only.
- **Known token shapes.** A table of patterns for the common cases: private key blocks
  (`-----BEGIN ... PRIVATE KEY-----` through the end line), `Bearer` and `Basic`
  authorization values, AWS access key ids and secret keys, GitHub tokens
  (`ghp_`, `gho_`, `ghs_`, `github_pat_`), Slack, Stripe, OpenAI and Anthropic style keys,
  Google API keys, JSON web tokens (three base64url parts), URLs with a password in them
  (`scheme://user:pass@host`), and Brine's own device and pairing tokens.
- **Assignments of sensitive names.** `NAME=value` and `name: value` where the name
  contains `password`, `passwd`, `secret`, `token`, `api_key`, `apikey`, `private_key`,
  `credential`, `auth`, or `cookie` (case-insensitive, also `export NAME=...` and JSON
  `"name": "value"`): the value is replaced, the name is kept, so the note still says
  "DB_PASSWORD was wrong" without the password.
- **`.env` content.** Any line that looks like `KEY=value` in a block of two or more such
  lines has all its values replaced, whatever the names. A note must never be a copy of a
  `.env` file. A note that mentions the path `.env` is fine.
- **High-entropy strings.** A token of 24 or more characters of `[A-Za-z0-9+/_-=]` with
  Shannon entropy above 4.0 bits per character and at least three character classes, that
  is not a git commit hash, a UUID, or a path. This catches what the lists miss, at the
  price of sometimes hiding a harmless random-looking string. That trade is on purpose:
  a hidden build id is cheap; a leaked key is not.

Marker: `[redacted]`, or `[redacted:<kind>]` (for example `[redacted:key]`), so the
reader knows something was there.

### Where it is enforced

- In `memory.Write`, the one function every path goes through, on the body, the `error`
  text, the file list and the names. There is no way to store without it: the memory
  package's insert statement is private to `Write`.
- **Defense in depth, on read.** Search and brief results go through the redactor again
  before they leave the daemon (so a secret added to the vault after a memory was
  written is still hidden from agents and from the UI). Redaction at read time does not
  change the file; the next time the memory is edited, it is rewritten clean.
- The `error_sig` is computed from the redacted text, so a signature can't carry a secret.
- Audit entries and event payloads for memory never contain note text.
- If redaction replaces more than half of a note's characters, the write is refused with
  "this looks like a secret dump", rather than storing a pile of markers.

It cannot promise to catch every secret in prose ("the password is hunter2 and we use
it for staging"). Where it can't be sure, nothing makes it safe; the UI says so next to
the Add button, and everything is easy to delete (below). That limit is stated in the
open questions.

### What is not captured at all

The daemon never reads a terminal's output into memory by itself. A session's screen is
only read by the orchestrator when it asks (`read_output`), and what reaches memory is
what the agent chooses to write, after redaction. So "a secret seen in the terminal" is
stored only if an agent copies it into a note, and then it is removed on the way in.

## How it reaches a new session or task

Three paths, from the one the user always has to the one that is optional.

1. **On demand, by MCP (always on when memory is on).** Every session's CLI and the
   orchestrator can call `memory_search` and `memory_related`. The tool descriptions
   tell the CLI when to use them ("before you debug an error, search for it"; "before
   you decide something that affects the whole project, check for a decision"). The
   orchestrator's micro system prompt gets one extra sentence to the same effect, only
   when memory is on.
2. **A project brief, at session start (optional, off by default).** A per-project and
   global switch, **Give new sessions a short brief** (`memory.brief`). When on, as a
   session starts, the daemon builds a brief and puts it in the session's first prompt
   path, in the same way a task's preamble is sent (and for a task, after that
   preamble): at most **1500 characters**, made of the pinned memories, then the
   project's most recent `decision` memories, then the strongest others by strength and
   recency, each one line (`kind: first 160 chars (id)`). It ends with "Use memory_search
   for more." It is plain text, redacted again on the way out, and it includes only
   memories of that project. The user can see exactly what was sent: the brief is
   recorded as a `memory.brief` audit entry with the ids included (not the text), and
   the UI shows it on the session.
3. **In the orchestrator's reasoning.** When the orchestrator starts a session for a
   project, it can call `memory_timeline(project)` to see what happened there lately.
   Nothing is automatic here: the daemon never decides for an agent.

Nothing is ever injected into a session of another project, and a memory from another
project is returned by search only when the caller asks across projects (see
`memory_search`'s `project`) or when an `error` edge points to it, flagged as coming from
another project.

## Search

`memory.Search(query, project?, limit)`:

1. FTS5 match on the query (prefix and stemming), best 50 by bm25.
2. If the query looks like an error, its `error_sig` is computed and memories with the
   same signature join the candidates (project or not).
3. One step along the edges from the top 10 candidates brings in their neighbors.
4. Final score: `bm25_normalized * 0.5 + recency * 0.2 + edge_strength * 0.2 + use * 0.1`,
   with a bonus for the same project as the caller and for `decision`/`fix` kinds.
   Pinned memories get no decay.
5. Top `limit` (default 8, max 20) are returned, each with: id, kind, project, the text
   (cut to 600 characters in a list, full in `memory_related`), the session link (id and
   name), when it was written, and **why** it matched (`words`, `same error`, `same file
as ...`, `linked`).

Embeddings are **optional and not built in 0.3's default path**. The schema leaves room
(a nullable `embedding` blob and a `memory.embeddings` setting, off) and a
`memory.Embedder` interface, but no embedder ships: using one means the user points
Brine at a local model server of their choice, which Brine calls with the memory text
(never with the user's LLM token). If it is off or unreachable, search is exactly as
above. Graph plus text search is the product.

## Size limits

| What                    | Limit                                                         |
| ----------------------- | ------------------------------------------------------------- |
| One memory's body       | 2000 characters (agents above it are refused, with the limit) |
| Memories per project    | 2000                                                          |
| Memories in total       | 20000                                                         |
| Memory file             | warn in the UI at 200 MiB; refuse new writes at 500 MiB       |
| Writes per session      | 30 per hour                                                   |
| Search results          | default 8, max 20, each cut to 600 characters                 |
| `memory_related` result | the memory, up to 10 neighbors                                |
| `memory_timeline`       | 50 entries per call, newest first                             |
| Session brief           | 1500 characters, 12 memories at most                          |
| Edges per memory        | 30 (the strongest are kept)                                   |

When a project is full, the least valuable memory is dropped on the next write: not
pinned, not `decision`, lowest strength and oldest, and the user is told in the UI
("Memory for this project is full; the oldest 20 were dropped"). Dropping is permanent
and goes through the same cleanup as forgetting (below).

## Forgetting

The user, and agents (carefully), can delete: `memory_forget`. Deleting must leave no
trace in the file, which with SQLite takes care in three places: the rows and their FTS
index entries, free pages that still hold old bytes, and the write-ahead log.

- **One memory** (`memory_forget(id)`): delete the row (the trigger removes the FTS
  entry and the edges cascade). `secure_delete=ON` zeroes the freed content in the pages.
- **A project** (`memory_forget(project)`), or **all**:
  1. Delete the rows in one transaction, and the FTS rows, rebuilt with the FTS5
     `'delete-all'` / `'rebuild'` commands so no index segment keeps old terms.
  2. `PRAGMA wal_checkpoint(TRUNCATE)`, which moves the log into the file and empties it.
  3. `VACUUM`, which rewrites the whole file without free pages; then checkpoint again.
  4. For `all`: close the database, delete `memory.db`, `memory.db-wal` and
     `memory.db-shm`, and create a fresh empty one. (This is the only way to be sure.)
- It runs while the daemon is up. Writes wait on the connection's single lock for the
  few seconds it takes; the file is small by design.
- It is audited (`memory.forget`, scope and count, never content).

**Who may forget what.** The user can always, in the UI. An agent may forget one memory
by id (they are fixing their own wrong note). `memory_forget` with `project` or `all`
is `RiskAlways`: it always needs the user's approval through the gate, whatever the
autonomy mode, and a CLI inside a session cannot confirm it for itself.

**With the project removed.** Removing a project from Brine asks "Also forget what Brine
remembers about it?" with the answer defaulting to no. Trashing a session does not
touch memory: the notes are the point, and they keep the session's name as a label.

## MCP tools

All are in the same MCP list as the orchestrator tools, listed only when memory is on.
Descriptions are in English and tell the agent when to use them.

| Tool                                                                | Does                                                                                                                                                                                                                                                                   | Risk                                              |
| ------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------- |
| `memory_search(query, project?, kind?, limit?)`                     | Search by words and by error. `project` limits to one project (default: the caller's own session's project, or all if the caller is the orchestrator). Returns the list above.                                                                                         | read                                              |
| `memory_related(id)`                                                | The full memory and up to 10 connected ones, with why they are connected. Counts as use.                                                                                                                                                                               | read                                              |
| `memory_write(note, kind?, project?, links?, files?, error?, pin?)` | Write a memory (kind defaults to `note`). `links` are memory ids. `error` is an error text to compute the signature from. Redacted. A session can write only to its own project; the orchestrator can name any. Pin is for the user only: an agent's `pin` is ignored. | read (rate-limited)                               |
| `memory_timeline(project, limit?, since?)`                          | What was written for a project, newest first, in a compact form.                                                                                                                                                                                                       | read                                              |
| `memory_forget(id \| project \| all)`                               | Forget one memory, a project's memories, or everything (see above).                                                                                                                                                                                                    | read for `id`, always-ask for `project` and `all` |

Where the tool is called from decides a session's project: the MCP connection already
knows which session it is, and so the project (the same way the orchestrator's tools
know the session today). A session cannot read or write another project's memory except
through an `error` edge in search results.

## API

All under `/api/v1/memory`, and answering `404` with `{"error":"memory is off"}` when
memory is off.

- `GET /memory` : list (`project`, `kind`, `q`, `limit`, `before`) for the UI; with `q`
  it is `Search`.
- `POST /memory` : write (the user's way): `kind`, `project`, `body`, `links`, `pinned`.
- `GET /memory/{id}` : the memory and its connections.
- `PATCH /memory/{id}` : edit the body, kind, pinned, links. The body is redacted again.
  Edits by the user keep `author: user` for that edit and bump `updated_at`.
- `DELETE /memory/{id}`, `DELETE /memory?project={id}`, `DELETE /memory?all=true`
  (the last two need `{"confirm":"forget"}` in the body).
- `GET /memory/status` : enabled, counts per project, file size, limits.
- `GET /memory/brief?project={id}` : the brief that would be sent now (to preview it).
- Settings (`PATCH /api/v1/settings`): `memory.enabled`, `memory.brief` (global), and per
  project `memory.brief`.
- Events: `memory.changed` (project id and kind of change, never text).

The routes live behind the same sign-in as the rest of the API. A view-only device
(`viewonly_test.go` shows how those are treated) can read memory but not write or delete.

## Turning it on and off

- `memory.enabled`, default **off in 0.3.0**, so the upgrade changes nothing. A single
  switch in Settings → Memory (and `brine config`). Turning it on creates `memory.db`.
- Turning it off stops everything above and leaves the file alone (the data is the
  user's, they can turn it on again). A separate **Forget everything** button deletes
  the file. Off with a leftover file is not an error.
- With it off, the package is never initialised: the daemon does not open the file,
  does not register the tools, routes or hooks, and the UI hides every memory entry. A
  test checks all of this (below).

## UI (mobile first, the current look)

- **Memory** page (a sidebar entry only when memory is on; a count badge is not shown,
  memory is not an inbox). A search box at the top, then a project filter and a kind
  filter as chips. The list below: each memory a card with the kind chip, the text (3
  lines, tap to open), the project, "written by Codex in session `auth-fix`, 12 days
  ago", and a pin icon. The empty state says what memory is and how it starts.
- **Memory detail** (a sheet on a phone, a side panel on desktop): the full text,
  the **source**: the session (a link that opens it, or its name in grey if the session
  is gone) and the task if there is one; the **Connected** list: related memories with
  the reason on each ("same error", "same file: `auth/login.go`", "linked"), each one
  tappable; and the actions: Edit, Pin, Link to..., **Forget**. Forget asks once and
  says "This is deleted from the file, not hidden."
- **Add a memory** sheet: kind, project, text, with a one-line note: "Don't paste
  passwords or keys. Brine removes what it can recognize, but not everything."
- **Timeline**: a toggle on the Memory page that shows one project's memories as a
  day-by-day list, with sessions and tasks as markers, so "what happened here this week"
  reads at a glance.
- On a **session** and on a **task review** screen (0.2): a small "Memory" line shows how
  many memories came from it and opens them; on a task it offers "Remember this" if the
  automatic memory was turned off for tasks.
- **Settings → Memory**: the switch, the brief switch (with the preview button, showing
  the brief of a project), the size (count, file size), **Forget a project** (a picker),
  **Forget everything**, and the note about what is never stored.
- **Project settings**: the brief switch for that project, and a count with a link to
  its memories.

## Out of scope for 0.3

Embeddings shipped with Brine, an LLM inside the daemon, automatic capture of terminals,
memory shared between machines or people, importing from other tools, per-CLI "memory
files" (like `CLAUDE.md`) written for the user, and a graph visualization. They come
later or never.

## Tests

- **Migration**: a new `memory.db` is created with the schema; `user_version` is
  stepped; re-opening is a no-op; opening a file from a newer version is refused with a
  clear error. `brine.db` is untouched.
- **Redaction** (`internal/redact`), table-driven: each token shape, private key
  blocks, URLs with passwords, sensitive-name assignments in shell, JSON and YAML forms,
  `.env` blocks, high-entropy strings, and a vault value found inside prose. Also
  **non-secrets are kept**: git hashes, UUIDs, ordinary paths, version numbers, and
  plain English around the word "password". A fuzz test checks that `Redact` never
  panics and is idempotent.
- **A secret seen in the terminal is not stored.** A fake session's screen contains an
  API key, a `.env` block and a vault secret; an agent (through the MCP handler) and the
  task hook write notes copying them. Then the test opens `memory.db` **raw** (reads
  every byte of the file and its `-wal`) and asserts that none of the secret strings
  appears anywhere, in the rows, the FTS index, the edges, the audit log and the events.
- **Forget leaves no trace.** Write memories containing a distinctive marker string in
  project A (and different ones in project B); `memory_forget(project A)`; read the whole
  `memory.db` and `memory.db-wal` bytes: the marker is absent (and B's is present);
  `-wal` is empty or gone; the file passes `PRAGMA integrity_check`; FTS queries for the
  marker find nothing. Same for `id` and for `all` (the files are recreated). The test
  also runs it with the marker written before a checkpoint and after, to cover both
  places the bytes can sit.
- **Edges and search**: same error signature across two projects links them; same file;
  the time cap; explicit links; decay by age; a use raises weight; pinned does not
  decay; ranking prefers the caller's project.
- **Error signature**: the same error with different paths, line numbers, hex addresses,
  and versions gives the same signature; two different errors do not.
- **Limits**: body too long refused; per-session rate limit; per-project cap drops the
  right memory and not a pinned one; the file-size refusal.
- **Gate**: `memory_forget(project)` and `(all)` need approval in every mode, `id` does
  not; a session cannot write to another project; an agent's `pin` is ignored.
- **Tasks hook**: a task reaching `review` writes one `task` memory with the summary,
  redacted; discarding it removes it; with no tasks package state, nothing happens.
- **Brief**: built from the right memories under 1500 characters; only the project's
  own; off by default; audit entry with ids, no text.
- **API**: every route, bad input refused, `404` when off; view-only devices can't write.
- **Off means unchanged.** With `memory.enabled` false: no `memory.db` is created, the
  MCP tool list equals the 0.2 list exactly (a golden test), no memory routes answer,
  no hook runs. The whole existing test suite passes with no edit.
- **Offline.** The tests run with the network disabled; a test asserts that the memory
  package opens no sockets (a dialer that fails the test is injected anywhere a client
  could be built).
- **UI** (vitest): the Memory list and filters, the detail's Source and Connected
  sections, the Forget confirmation, the Add sheet's warning, the Settings switch, and
  the hidden entries when memory is off.
- `scripts/check.sh`-level checks stay green: prettier, eslint, tsc, vitest, gofmt,
  `go vet`, `go test ./...`.

## Done when

1. **A solved error is found again.** An error is solved in session A (the agent writes a
   `fix` memory with the error text); in a new session B, in another project, the
   orchestrator calls `memory_search` with the same error (different paths and line
   numbers) and gets the fix, with a link to session A and the note that it came from
   another project.
2. **A decision is found with its source.** "What did we decide about auth in project X?"
   returns the `decision` memory about auth, ranked above unrelated ones, with the id and
   name of the session it came from, and the link opens that session in the UI.
3. **A secret is not stored.** A secret that appears in a session's terminal and is
   copied into a note is not in the memory file, its log, its index, the audit log or any
   event (a test proves it).
4. **Forget leaves nothing.** `memory_forget(project)` leaves no trace of that project's
   content in `memory.db` or its log, after the checkpoint and the vacuum (a test proves
   it), and the daemon keeps working.
5. **It works offline**, with no network and no account.
6. **Off is unchanged.** With `memory.enabled` off, Brine behaves exactly as in 0.2 and
   the existing tests pass without changes.
7. The user can see every memory, where it came from, what it is connected to, and edit
   or forget it, from a phone.
8. A memory written by one CLI is found by another through the Brine MCP.

## Open questions

- **Is pattern-based redaction enough?** It is the best a local, offline module can do,
  but it misses secrets written as plain prose. Options: also refuse notes the user
  hasn't seen (a preview on agent writes, noisy), or show a "check this" flag on notes
  with low-confidence hits. For 0.3 the answer is the warning and easy deletion.
- **Should memory default to on?** The design says off for the first release so that
  upgrading changes nothing, and asks again at 0.4 once people have used it.
- **Edges by agents.** Should `memory_write` accept free `links` to anything, or only
  ids returned earlier in the same session? Free ids can be guessed (they are random, so
  it is hard), but a session should perhaps only link what it has seen.
- **Cross-project retrieval by error.** It is the useful part, and the one that moves
  information between projects. If two projects belong to different clients, the user
  may not want that. A per-project "keep this project's memory to itself" switch would
  cost little; the design leaves it out until someone asks.
- **Half-life and weights** (90 days, the 0.5/0.2/0.2/0.1 score) are guesses; they need
  real use to tune. They are constants in one place so they can be changed.
- **Encrypting `memory.db` at rest.** The data directory is owner-only, like `brine.db`
  and its sealed secrets, and a notes file should be no more sensitive than the code.
  If a user wants more, disk encryption does it. A passphrase on the file would make
  the daemon unable to start unattended. Not planned.
- **Brief timing.** The brief is sent once, at start. Should it be sent again after a
  `/clear` in the CLI? Not detectable on every CLI today.
- **Task memories when the user asks for changes.** The memory is written at the first
  `review`; the follow-up round should update it, not add a second. The design says
  update by task id; whether that is always right is left to try.
