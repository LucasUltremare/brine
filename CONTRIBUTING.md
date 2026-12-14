# Contributing

Thanks for helping. Bug reports, ideas and pull requests are welcome.

## Before you start

- For anything bigger than a small fix, open an issue first so we can agree on the approach.
- Security problems go through [SECURITY.md](SECURITY.md), not public issues.

## Building and checking

See the README's **Develop** section. Before opening a pull request, run:

```sh
pnpm install
pnpm format:check && pnpm lint && pnpm typecheck && pnpm test && pnpm build
gofmt -l . && go vet ./... && go test ./...
(cd desktop && pnpm install && node --test)
```

Pull requests need tests for new behaviour. A few rules the code relies on (the README has
the full list): secrets reach a CLI only on stdin, host-side git never runs in a session
clone after its container started, files written by a container are untrusted, every action
that changes state is audited, and view-only devices cannot change anything.

## Texts and translations

Write the UI's texts in English, where they are used: the build finds them and puts the
translation lookup around them (`ui/i18n/transform.ts` explains the rules). Then add the
Brazilian Portuguese text to `ui/src/i18n/pt-BR.json`; `pnpm test` lists what is missing. If
you do not speak Portuguese, put the English text there and say so in the pull request.

## Contributor License Agreement

Before we can merge your first pull request, you need to agree to the
[Contributor License Agreement](CLA.md). To do that, add this comment to your pull request:

> I have read the CLA Document and I hereby sign the CLA

A bot asks for it on your first pull request and records your signature, so you only sign
once.

You keep the copyright in your contribution. The agreement lets the project also offer
Brine under other licenses (for example in a hosted service), which an AGPL-only
contribution would not allow.
