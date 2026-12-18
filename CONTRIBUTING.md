# Contributing to kadi

Thanks for your interest. Kadi is in early development, so things move and
break. This page is the short version; the binding rules for anyone changing
the code, human or AI, are in [AGENTS.md](AGENTS.md). Everyone taking part
follows the [code of conduct](CODE_OF_CONDUCT.md).

## Before you start

- For a bug or an idea, open a [GitHub Issue](https://github.com/dhruvsoni-2001/kadi/issues) first, so we can agree on the shape before code is written.
- For a **security problem**, do not open an issue. Follow the [security policy](SECURITY.md).
- Large changes are easier to accept when they start as an issue and stay small.

## Build and test

You need Git, Go (at least the version in [go.mod](go.mod)) and a C compiler.
The full setup is in the [README](README.md#run-it-from-source).

Every build, vet and test needs the `sqlite_fts5` tag:

```sh
go build -tags sqlite_fts5 ./...
go vet -tags sqlite_fts5 ./...
go test -tags sqlite_fts5 ./...
```

Before you open a pull request, make sure:

- `gofmt -l .` prints nothing (the code is formatted).
- `go vet -tags sqlite_fts5 ./...` passes.
- `go test -tags sqlite_fts5 ./...` passes, including the race tests on the
  packages you touched (`go test -race -tags sqlite_fts5 ./...`).

CI runs these on Windows and Linux for every pull request.

## A few house rules

These come from [AGENTS.md](AGENTS.md); read it in full before a real change.

- **Local by default.** Kadi listens on `127.0.0.1` only. Every outbound HTTP
  request goes through the network guard; only `internal/web` and `internal/app`
  may import networking packages, to answer their own page.
- **Secrets are removed before text reaches the database or a model.**
- **No new heavy requirements.** A user must not need Docker, Python, Node or a
  database server to run kadi.
- **New dependencies** need a reason, a compatible licence and a note on whether
  they use cgo, recorded in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

## Pull requests

- Keep each pull request to one change.
- Update the [changelog](CHANGELOG.md) under **Unreleased** when the change is
  visible to users.
- Explain what you changed and how you checked it.

## Licence

By contributing, you agree that your contribution is licensed under the
[Apache License 2.0](LICENSE), the same as the rest of kadi.
