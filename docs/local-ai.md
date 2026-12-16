# Local AI (beta)

Built 2026-12-15. Experimental: everything the user sees says **Beta**. Local models run in
[Ollama](https://ollama.com) on the computer running Brine. They are free and private, and
much weaker than Claude, GPT or Gemini.

## Pieces

| Piece                                  | What it does                                                                                                                                     |
| -------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------ |
| `internal/hwinfo`                      | Reads CPU, RAM, GPUs and the likely backend (cuda, rocm, metal, cpu). Read-only, cached 60 s. `GET /api/v1/local-ai/hardware`, `brine doctor`.   |
| `cmd/brine/localai_hw.go`              | Converts `hwinfo.Report` into `localai.Machine`. Copies sizes only; `Machine.Budget` applies the Metal share and the VRAM reserve.               |
| `internal/localai`                     | Ollama client, download queue (`localai.pull` events), curated catalog, fit estimates, tool support, the 32k copies, the OpenAI-compatible list. |
| `internal/llmproxy`                    | The `/llm/` proxy that local sessions and the local chat talk to.                                                                                |
| `internal/session/local.go`            | The `local` CLI: model check at create, proxy URL and token for the container.                                                                   |
| `cmd/brine-launch/local.go`            | Starts Claude Code against the proxy.                                                                                                            |
| Settings → Local AI, new session, chat | Hardware card, models, other runtimes; the model picker; the warnings.                                                                           |

## Sessions with a local model

1. The new-session dialog lists installed models from `GET /api/v1/local-ai/session-models`.
   Only models whose `/api/show` capabilities include `tools` can be picked; the others are
   named, with why. `brine session new --cli local --model NAME` does the same from the CLI.
2. `Manager.Create` asks `localai.PrepareSession` before reserving the session: Ollama must be
   0.14 or later (the Anthropic Messages API), the model installed and able to call tools.
   It then makes `<model>-brine-32k` with `/api/create` (`from` the model, `num_ctx`
   32768), which shares the weights. That is how the context is forced: Ollama's Anthropic
   endpoint takes no options, and its default context silently cuts agents' long prompts.
   The copies are hidden from the lists and removed with their model.
3. The container gets `BRINE_LLM_URL` (the proxy, on the MCP endpoint, as containers see it)
   and `BRINE_LLM_MODEL`, plus the host gateway that the Brine agent also gets. The token
   arrives on brine-launch's stdin.
4. `brine-launch start --cli local` runs `claude` with `ANTHROPIC_BASE_URL` (the proxy),
   `ANTHROPIC_AUTH_TOKEN` (the token), the model for every model role, at most 8192 output
   tokens, and `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`. Anthropic credentials are
   removed from its environment. It prints a beta banner, and a warning when it can open a
   connection to port 11434 on the host by itself.

## The proxy

- Token: `brine_llm_<session id>_<HMAC>` with the MCP key (`orch.Tokens.LLM`) and its own
  label, so it never works as an MCP token and the other way round. Nothing is stored; a
  token is good only while its session is running (or starting) with the `local` CLI.
  Stopped, paused, trashed and deleted sessions are refused (`session.LocalModel`).
- Routes: only `POST /llm/v1/messages` and `POST /llm/v1/messages/count_tokens`; the query
  is dropped. Everything else is 403 (with a token) or 401 (without).
- Model: replaced by the session's `<model>-brine-32k`. Brine's machine (the chat) may name
  any `*-brine-32k` model, and nothing else: each conversation picks one, checked when the
  conversation starts and before every turn.
- Headers: only `Content-Type`, `Accept`, `anthropic-version` and `anthropic-beta` go
  upstream; only `Content-Type` and `Cache-Control` come back. Requests with an `Origin`
  are refused. Bodies are limited to 32 MiB, and each session to 4 requests at once.
- Answers stream through as they come (server-sent events).

## Brine's chat

A conversation on **Local (beta)** keeps its model (`chat_threads.model`). Each turn runs
`brine-launch chat --cli local --llm-url URL --model <model>-brine-32k`, which is `claude -p`
with the same environment as a local session. The UI shows a quality warning above it.

## Other runtimes

Settings takes the address of an OpenAI-compatible server (LM Studio, `llama-server`) and
lists `GET /v1/models`. Not done, on purpose:

- Sessions and the chat on such a server. Claude Code speaks Anthropic's Messages API;
  some of these servers have it, some do not, and Brine cannot check tool support or set
  the context there. It needs a translation layer or per-server checks.
- Ollama in a container managed by Brine. GPUs need passthrough per runtime and vendor
  (NVIDIA Container Toolkit / CDI, `/dev/kfd` for ROCm, nothing on macOS), the models need
  a volume, and the container's port would be one more thing for sessions to reach.

## Security notes

- Ollama has no authentication. The proxy only limits what Brine hands out; it cannot stop
  a container that reaches Ollama by itself. Docker Desktop and Podman machines (macOS,
  Windows) let every container reach the host's loopback through `host.docker.internal` /
  `host.containers.internal`. A local session warns when it can reach port 11434
  directly.
- Rootless Podman on Linux (also inside WSL): a container reaches the endpoint on loopback
  over the network only when the host's whole loopback is opened to it (Ollama, Brine's UI,
  other programs). Brine does not do that. The daemon also listens on a Unix socket,
  `<data>/run/brine.sock`, and mounts that folder read-only into the local sessions and the
  agent's machine only. `brine-launch init` relays `127.0.0.1:7434` inside the container to
  it. The socket serves the same endpoint, so every request still needs its token.
- Where the socket cannot be used (SELinux in enforcing mode, a data folder whose path is
  too long for a socket), Brine falls back to `allow_host_loopback` for the agent's machine,
  and refuses local sessions and local chat (`session.ErrLocalLoopback`).
- On Linux with Docker Engine or rootful Podman, Ollama on `127.0.0.1` is out of
  the containers' reach.
- The proxy token is in the CLI's environment inside the container, like the account
  tokens of other sessions. It is worth only that session's model while that session runs.
- The model a session runs can call tools in the session's container, like any agent there,
  and is more easily steered by what it reads (prompt injection) than Claude.
