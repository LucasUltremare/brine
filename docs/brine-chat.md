# Brine's chat

Built 2026-12-11. "Ask Brine" is now a chat with Brine itself, with a **Chat** tab and a
**Shell** tab. Before this, "Ask Brine" opened a terminal running a coding CLI wired to
Brine's MCP (`internal/orch`). That terminal still works
(`brine ask`), but the UI now opens the chat.

## What it is

- **Brine is not a coding agent.** It talks, and it acts only through Brine's MCP tools:
  list and create sessions, send them instructions, read their screens, wait for them,
  stop them and publish their branches. The sessions do the coding.
- **It runs on the official CLI the user connected** (rule 5): Claude Code, Codex or Gemini
  CLI, picked per conversation (default: the first one connected). Each turn is one
  headless run of that CLI. The CLI keeps its own history, and the next turn resumes it.
  Brine never calls a model API and never sees the model's credentials beyond handing them
  to the CLI's process.
- **Brine's machine** is the container the chat runs in: one session (`brine`, CLI
  `shell`) in the internal `brine-agent` project. The Shell tab is a terminal in that
  container. It can run every CLI, so each CLI's sign-in folder is mounted there.

## How a turn runs

```
UI  POST /api/v1/chat {text, thread?, cli?}
      → internal/chat: store the message, start the turn (one per conversation, 3 at once)
      → docker/podman exec -i <machine> brine-launch chat --cli X --thread T [--resume R]
           stdin: the account's secret + the machine's MCP token, "---", the message
      → brine-launch runs, in ~/.brine-chat/T:
           claude -p --output-format stream-json --verbose --include-partial-messages
                  --tools "" --strict-mcp-config --mcp-config {brine} --allowedTools mcp__brine
                  --append-system-prompt <persona> (--session-id T | --resume T)
           codex exec [resume <thread id>] --json --skip-git-repo-check
                  -c sandbox_mode="read-only" -c approval_policy="never" -c mcp_servers.brine…  -
           gemini -p "" -o stream-json --skip-trust --allowed-mcp-server-names brine
                  (--session-id T | --resume latest)
      → stdout (JSON lines) is parsed per CLI into parts: text, and tool cards
UI  GET /api/v1/chat/T/live: NDJSON, each line the whole reply so far, then {"done":true}
```

- **Persona.** Claude Code gets it with `--append-system-prompt`. Codex and Gemini CLI read
  it from the `AGENTS.md` and `GEMINI.md` that `brine-launch` writes in the conversation's
  folder.
- **Only Brine's tools.**
  - Claude Code runs with `--tools ""` and `--strict-mcp-config`.
  - Codex runs with a read-only sandbox.
  - Gemini CLI runs non-interactively, so its write and shell tools, which need
    confirmation, are left out. Only the `brine` MCP server is allowed.
  - Destructive actions still go through the approval engine; approvals show in the usual
    dock.
- **Stop.** `brine-launch chat-stop` ends the CLI's process group inside the container.
  Ending only the local `exec` client would not stop it.
- **History** lives in SQLite (tables `chat_threads` and `chat_messages`, migration 5). A
  conversation stays with the CLI it started on, because only that CLI can resume it. With
  a Codex API key, Codex's home is `~/.brine-chat/.codex`, so conversations survive a
  restart of the machine.
- **Other devices** get a `chat.changed` event and follow the live reply with the same
  endpoint. View-only devices can read but not send.

## Attached files

Paste a screenshot, drop files on the message box or use its **+** (10 files a message,
20 MB each).

1. `POST /api/v1/chat/files?name=…` puts each file in `/tmp/brine-files/<random>/` in
   Brine's machine, inside the container and outside every project.
2. The message names the paths in `files`, and `brine-launch chat --file` hands them over:
   images and PDFs inside the message for Claude Code, images with `--image` for Codex, and
   text files as text for all three. Gemini CLI does not take images in an unattended run
   (0.73), so Brine is told it cannot see the picture instead of guessing.
3. The files are removed when the turn ends, however it ends. One that was never sent goes
   after an hour. The conversation keeps only the file's name. The CLI keeps its own
   history, as it does with text, and the model's provider gets the file, as it does with
   any message.

`give_file` is the MCP tool that copies an attached file into a session, so Brine can pass a
screenshot on. Only Brine's own chat may use it.

In a **session's terminal** the same happens with `POST /api/v1/sessions/{id}/files`, and the
path is typed for you: Claude Code turns the path of an image into the image. Brine cannot
know when the CLI has read it, so those files stay for an hour, or until the session stops.

## UI

- `/brine` (new chat), `/brine/c/<id>` (a conversation), `/brine/shell`.
- Replies render from a small Markdown reader that builds React elements (no HTML
  injection; only http/https links). Tools show as cards ("Looked at the sessions",
  "Started a session"…), which open to their input and result.
- Phone: the conversation list is a sheet and the composer stays above the keyboard.
- **Ask Brine from any screen.** The Ask Brine button (sidebar, page headers, the
  terminal's rail) opens a panel docked on the right: chat, Brine's shell and the
  conversation list, without leaving the page. Pages make room for it on wide
  screens; on phones it covers the screen. Its state lives in `sessionStorage`
  (`brine.dock`), so it stays open across pages. The full page is one click away.
- **Live sessions in the sidebar.** Each folder (and Unfiled) lists its running
  sessions with their state: working, waiting on you, starting. Waiting comes first.

## Connecting accounts

The sign-in terminal no longer waits in silence. If Brine cannot start the sign-in
container, the terminal shows the error and suggests `brine doctor`. If nothing
has printed after 12 seconds, it says the container is still starting (the first
Podman start can take minutes while the image is prepared). Saving an API key
times out after 20 seconds with a clear message instead of a button that spins.

## Fixed along the way

- **Brine's MCP answers are JSON objects** (`{"sessions": [...]}`, `{"projects": [...]}`),
  not bare arrays. Gemini CLI reads JSON text as `structuredContent`, which MCP requires to
  be an object, so `list_sessions` failed in Gemini CLI. This also affected Gemini sessions
  driving Brine from a terminal.
- **Codex retries** ("Reconnecting… 2/5") are `error` events. They count only if the turn
  never completes.

## Tested

- **Unit tests:**
  - the three parsers;
  - the service: turn, resume, Stop, a failing CLI, Delete, and the secret only on stdin;
  - `brine-launch chat`'s argv and input;
  - the Markdown reader;
  - the routes;
  - MCP answers are objects.

  `go test -race ./...` passes, and so do the UI's lint, typecheck, tests and build.

- **End to end on the disposable `brine-test` VM:** the real CLIs in the real image
  (Claude Code 2.1.341, Codex 0.176.0, Gemini CLI 0.73.0) ran against a fake model server
  on this computer that speaks the Anthropic, OpenAI Responses and Gemini APIs. Test keys
  only.
  - **Claude Code:** the reply streamed, `list_sessions` was called through Brine's MCP,
    and the answer rendered. The follow-up resumed the session. The model received only
    Brine's 13 tools plus the persona.
  - **Codex:** it connected to Brine's MCP, the persona came from `AGENTS.md`, the reply
    rendered, and the follow-up resumed with its history. Codex now loads MCP tools on
    demand ("deferred tool namespaces"), so the fake server could not drive a Codex tool
    call. The Codex tool-card parsing is covered by unit tests only.
  - **Gemini CLI:** the reply streamed, `list_sessions` was called and returned a result
    after the fix above, and the follow-up resumed.
  - **Stop** ended the CLI inside the container and kept the partial reply ("Stopped.").
- **Screenshots** (headless Chrome, 1440×900 and an iPhone-sized screen): the empty
  state, a conversation, an open tool card, a reply streaming, the shell, and the
  conversation sheet.

**Not tested:**

- real model accounts;
- a real Codex model loading and calling Brine's tools;
- Podman.
