# kadi

A local-first knowledge graph engine, written in Go. Kadi will index source code, PDFs, Markdown and tickets into one encrypted graph that people can explore and AI agents can query.

> **Status:** early design. There is nothing to install yet.

## Goals
- **One graph** for code, documents and tickets, linked to each other.
- **Local by default.** One binary, one encrypted database file per workspace, no telemetry.
- **Parsers first, AI second.** Code is indexed without a language model. Only free-form text uses a small local one.
- **Useful to AI agents.** A Model Context Protocol (MCP) server answers questions within a fixed token limit.
- **Modest hardware.** The target is a laptop with 4 GB of video memory, without Docker or Python.

## Learn more
- [Architecture](docs/architecture.md): how the parts fit together
- [Changelog](CHANGELOG.md): what has changed
- [Security policy](SECURITY.md): how to report a vulnerability
- [AGENTS.md](AGENTS.md): rules for anyone, human or AI, changing the code

Use GitHub Issues for bugs and ideas, but not for security problems.

## Licence
[Apache License 2.0](LICENSE). Unless you say otherwise, contributions you submit are under the same licence.
