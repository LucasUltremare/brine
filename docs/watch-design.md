# Repository watcher: news from each project's remote

Status: built for 0.3. Code: `internal/watch`, `internal/api/watch.go`, Settings → Notifications
(the switch) and a project's page (Update).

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

- **Private GitHub repositories.** When the computer's git cannot read a GitHub remote, the
  same `ls-remote` runs in a short-lived container that mounts the GitHub sign-in
  (`orch.GitHubRepos.ListHeads`). Brine never reads the token.

## Getting the code

The watcher only tells. `POST /api/v1/projects/{id}/update` (the Update button on a project,
`brine project update NAME`) brings the branch checked out in the project's folder up to its
remote (`internal/orch/refresh.go`):

- a folder with uncommitted changes is left as it is, and the answer says why;
- fast-forward when the folder has no commits of its own. When it has (`diverged.go`), the
  answer lists them and the person picks: **keep both** (a merge, tried in a worktree of its own,
  so a conflict never shows up in the folder) or **use the remote's**. When the remote already has
  every one of those changes as other commits (`git cherry`), Brine takes the remote's by itself.
  Each time, a branch `brine/backup-<branch>-<time>` keeps what the folder was at, the files move
  as in a branch switch (git refuses to overwrite files it does not know), and nothing is pushed;
- the computer's git fetches. When it cannot read a GitHub repository, a container with the
  GitHub sign-in fetches into a repository of its own and hands over a bundle (plain data);
- running sessions keep their own copies. New ones start from the new code.

New sessions do not wait for that button (`internal/session/remote.go`, `gitx.StartOf`). When the
folder has the remote's default branch checked out and is only behind it, a new session starts
from the remote's newest commit:

- Brine fetches first, into `refs/remotes/origin/*` only: the folder's branches, index and files
  stay as they are, its hooks do not run and nothing is asked. When the computer's git cannot read
  a GitHub repository, the project's GitHub account does, as above;
- the session waits 5 seconds at most. A slower fetch goes on for the next one, and offline it
  starts from what was fetched before. An answer is good for 30 seconds, a failure for 2 minutes;
- a folder on another branch, or with commits of its own, is where the person works from: the
  session starts from the folder. So does a project with no `origin`, and `--ref` still wins.

This is apart from `watch.enabled`: it happens only when a session is created.

`behind` in `GET /api/v1/watch` says that the remote has commits the folder does not.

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

- How many commits are new: `ls-remote` gives only heads, and counting would need a fetch.
