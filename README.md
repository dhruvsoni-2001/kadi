# kadi

A local-first knowledge graph engine, written in Go. Kadi will index source code, PDFs, Markdown and tickets into one encrypted graph that people can explore and AI agents can query.

> **Status:** early development. Kadi can index Go, JavaScript, TypeScript, Python, C, C++ and Java code, the web routes and requests that join a frontend to its backend, Prisma database schemas, Markdown documents, and the links in HTML, CSS and SVG files, and answer questions about them in a desktop app (Windows), in your browser, from the command line or for AI agents. Download it from [Releases](https://github.com/dhruvsoni-2001/kadi/releases) or build it from source.

## Goals
- **One graph** for code, documents and tickets, linked to each other.
- **Local by default.** One binary, one encrypted database file per workspace, no telemetry.
- **Parsers first, AI second.** Code is indexed without a language model. Only free-form text uses a small local one.
- **Useful to AI agents.** A Model Context Protocol (MCP) server answers questions within a fixed token limit.
- **Modest hardware.** The target is a laptop with 4 GB of video memory, without Docker or Python.

## Run it from source

**You need**
- [Git](https://git-scm.com/downloads).
- [Go](https://go.dev/dl/), at least the version in [go.mod](go.mod). Go 1.21 and later download the right version by themselves.
- A C compiler, because the database and parsers are written in C:
  - **Windows:** `winget install BrechtSanders.WinLibs.POSIX.UCRT`, then open a new terminal
  - **Debian or Ubuntu:** `sudo apt install build-essential`

macOS is not tested yet.

**Build and run on Windows**

```powershell
git clone https://github.com/dhruvsoni-2001/kadi.git
cd kadi
go build -tags sqlite_fts5 -o bin/kadi.exe ./cmd/kadi
.\bin\kadi.exe version
```

**Build and run on Linux**

```sh
git clone https://github.com/dhruvsoni-2001/kadi.git
cd kadi
go build -tags sqlite_fts5 -o bin/kadi ./cmd/kadi
./bin/kadi version
```

This prints `kadi dev`. On Windows, `.\bin\kadi.exe` without anything after it opens the [desktop app](docs/running.md#the-desktop-app). To index your own code, follow the [quick start](docs/running.md#quick-start). To let an AI agent use it, see [Connect an AI agent](docs/running.md#connect-an-ai-agent).

**Run the tests**

```sh
go test -tags sqlite_fts5 ./...
```

The first run compiles the database and parsers, so it can take several minutes. Later runs take seconds. Lines such as `hmac check failed` are expected: the tests open a database with the wrong key on purpose.

**If something fails**

| Message | Fix |
|---|---|
| `undefined: build_with_tags_sqlite_fts5` | Add `-tags sqlite_fts5` to the command |
| `build constraints exclude all Go files` | Go found no C compiler. Install one and open a new terminal. If it still fails, set the environment variable `CGO_ENABLED` to `1` |

## Learn more
- [Running kadi](docs/running.md): what works today, examples, tests and speed checks
- [Architecture](docs/architecture.md): how the parts fit together
- [Changelog](CHANGELOG.md): what has changed
- [Security policy](SECURITY.md): how to report a vulnerability
- [Contributing](CONTRIBUTING.md): how to build, test and propose a change
- [Code of conduct](CODE_OF_CONDUCT.md): how we treat each other
- [AGENTS.md](AGENTS.md): rules for anyone, human or AI, changing the code

Use [GitHub Issues](https://github.com/dhruvsoni-2001/kadi/issues) for bugs and ideas, but not for security problems. See [Contributing](CONTRIBUTING.md) first.

## Licence
[Apache License 2.0](LICENSE). Unless you say otherwise, contributions you submit are under the same licence.
