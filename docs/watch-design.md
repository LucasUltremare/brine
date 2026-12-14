# Repository watcher: news from each project's remote

Status: built for 0.3. Code: `internal/watch`, `internal/api/watch.go`, Settings → Remotes.

Sessions work on their own copies of a project, so while they run the project's remote
(usually GitHub) moves on without anyone noticing: a teammate merges into `main`, a
release branch gets a fix. The watcher checks every project's remote now and then and
says what is new, so you know when to rebase a session or start a new one from fresh
code.

## Fixed constraints

- **Read only.** One `git ls-remote --symref origin HEAD 'refs/heads/*'` per project, run
  in the project's folder on this computer. Nothing is fetched, no ref is written, the
  work tree is not touched. Session clones are never opened (the gitx rule: host-side git
  never runs inside a session clone).
- **Never asks.** git runs with `GIT_TERMINAL_PROMPT=0`, `GCM_INTERACTIVE=never`, no
  askpass and SSH in batch mode. The user's own credential helpers and SSH keys still
  work; a remote that needs a password it does not have shows as an error.
- **Off by default, and off means unchanged.** `watch.enabled` is false until the user
  turns it on. Off, no git runs, nothing is saved and no event is published.
- **No credentials shown.** Remote URLs and git errors lose any `user:password@` before
  they reach the API, the UI or the log.

## What is followed

For each project with an `origin` remote:

- the default branch (the remote's `HEAD`);
- the branches of the project's sessions that are not trashed or deleted;
- branches matching the user's patterns (`watch.branches`, `path.Match` globs such as
  `release/*`, at most 20).

## What counts as news

The first look at a project only remembers where its followed branches are. After that,
each check compares with the last one:

| kind      | meaning                                                      |
| --------- | ------------------------------------------------------------ |
| `moved`   | the branch points at a new commit (new commits or a rewrite) |
| `new`     | a followed branch appeared on the remote                     |
| `deleted` | a followed branch is gone from the remote                    |

The last heads seen are kept in the `watch.seen` setting, so news that arrives while
Brine is stopped is reported at the next check. Removed projects are forgotten.

Each piece of news is published on the event hub as `repo.updated`
(`watch.Update`: project, branch, default, kind, old and new commit). New commits on a
default branch also send a Web Push. Other kinds only show in the app.

## Settings and API

- `PATCH /api/v1/settings {"watch": {"enabled": true, "interval_minutes": 15, "branches": ["release/*"]}}`:
  validated all or nothing (interval 5 to 1440 minutes) and audited (`set_watch`).
- `GET /api/v1/watch`: settings, last and next check, per project (remote without
  credentials, default branch, followed heads, error) and the last 50 updates.
- `POST /api/v1/watch/check`: check now (409 while off or while a check runs). View-only
  devices can read but not check.

The daemon looks at the settings every 30 seconds, so turning the watcher on or off or
changing the interval takes effect without a restart.

## Not in this version

- Projects cloned from GitHub through Brine whose repository is private: the GitHub sign-in
  lives in a folder only containers mount, and the host's git may have no credentials for
  them. Those projects show an error. Running `ls-remote` in a short-lived container that
  mounts the sign-in (as Publisher does) would fix this.
- How many commits are new: `ls-remote` gives only heads, and counting would need a fetch.
