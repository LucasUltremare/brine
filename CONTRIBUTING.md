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
text in every language to its file in `ui/src/i18n/` (`pt-BR.json`, `fr.json`…); `pnpm test`
lists what is missing in each. If you do not speak a language, put the English text in its file
and say so in the pull request.

### Adding a language

1. Copy `ui/src/i18n/pt-BR.json` to `ui/src/i18n/<id>.json` (a BCP 47 tag such as `es` or
   `pt-BR`) and translate the values. The keys stay English and in the same order;
   keep `{0}`, `{1}`…, commands, file names and product names as they are.
2. Add one line to `LANGUAGES` in `ui/src/lib/languages.ts`, with the language's name in that
   language. That is all the code needs: the setting, the automatic choice (by the first part of
   the browser's language, so `es-MX` picks `es`), the build and the tests read that list.
3. Messages of a preview opened in its own tab are in `internal/preview/pages.go`, keyed by
   the first part of the tag (`es`, `pt`); add them there if they are missing.
4. Run `pnpm test` (it checks every registered language for missing, leftover and broken
   texts), then look at the screens at phone width: buttons and tabs should stay about as
   short as in English or Portuguese.

The build makes each language a file of its own, and a device downloads only the one it shows.
`ui/i18n/plugin.ts` decides what is a text from the keys of `pt-BR.json`, so a new text goes
there too.

## Contributor License Agreement

Before we can merge your first pull request, you need to agree to the
[Contributor License Agreement](CLA.md). To do that, add this comment to your pull request:

> I have read the CLA Document and I hereby sign the CLA

A bot asks for it on your first pull request and records your signature, so you only sign
once.

You keep the copyright in your contribution. The agreement lets the project also offer
Brine under other licenses (for example in a hosted service), which an AGPL-only
contribution would not allow.
