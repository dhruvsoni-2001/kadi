# Architecture

This describes the intended design. So far modules 1, 2 and 5 exist, and the main parts of 3 and 4. Instead of watching files all the time, kadi checks for changes before it answers an agent. Markdown documents are read by `internal/parser/doc`.

## Principles
1. **Deterministic first.** Never use a language model for structure that a parser can extract.
2. **One file per workspace.** Each workspace is a single encrypted database that is easy to back up or delete.
3. **Offline by default.** No telemetry, and no outbound connections unless the user allows them.
4. **Limited resource use.** Background work has worker limits and optional pauses.
5. **Fixed token limits.** Agent answers shrink to fit: full code first, then signatures, then names.

## How data flows

```text
Files: code, PDFs, Markdown, tickets
                |
Watcher, ignore rules, change detection
                |
Redaction of secrets and personal data
         |                 |
   Code parser      Document parser
   (no model)     (small local model)
         |                 |
       Encrypted graph database
         |                 |
     MCP server       Web graph view
```

## Planned technology

| Part | Choice |
|---|---|
| Storage | SQLite with SQLCipher encryption |
| Search | SQLite FTS5 for keywords and sqlite-vec for meaning, with the rankings combined |
| Search by meaning | A small static model (Model2Vec format) that runs inside kadi: a vector for each word piece, averaged. No graphics card or other program |
| Code parsing | Tree-sitter: TypeScript, JavaScript, Go, Python, C, C++ and Java. More languages follow, each with its official grammar |
| Documents | PDF text extraction and Goldmark for Markdown |
| Local language model | Any OpenAI-compatible endpoint, such as llama.cpp or LM Studio |
| Agent access | Model Context Protocol over stdio, with the official Go library. HTTP may follow |
| Desktop app | One window with the web view in it, shown by the WebView2 Runtime that is part of Windows 11. Requests of the page are answered inside the program, without a port. Terminals use the Windows pseudo console and xterm.js |
| Web view | Plain JavaScript that draws on a canvas, embedded in the binary. No library and no build step, so no Node |

## Data model
- **Files** are tracked by a hash, which covers the file's nodes and links, so only files with a different result are written again. All code files are read each time, because a change in one can give calls in others a new target.
- **Nodes** are things: functions, routes, tables, document sections, people, tickets.
- **Edges** are relationships, such as `CALLS`, `IMPORTS` or `MENTIONS`. Each records where it came from and how certain it is.
- **Calls** are stored once for each place they are written, with their position, condition and timing. This is how kadi can show what runs first. Reading code can't always tell what will run, so each link is marked certain, possible or observed.
- **Links between files** use a node's permanent key. They survive when one of the files is indexed again, and show as unresolved if the target is missing.
- **Audit entries** record agent requests. Each includes the previous entry's hash, so changes can be detected.

## First modules

Built in this order. Redaction comes before ingestion because files must be redacted before they are stored.

| Order | Package | Purpose | Done when |
|---|---|---|---|
| 1 | `internal/store` | Encrypted storage, search and graph queries | The file can't be read without its key; changed audit entries are detected |
| 2 | `internal/security` | Keys, redaction and the outbound connection block | Fake secrets are removed from text; outbound calls are blocked by default |
| 3 | `internal/ingest` | File watching, ignore rules and change detection | Changing one file indexes only that file; deleting it leaves nothing behind; fake secrets never reach storage |
| 4 | `internal/parser/code` | Symbols and links between files | Calls and imports resolve across files without a model |
| 5 | `internal/query`, `internal/mcp` | Agent queries within a token limit | An MCP client gets search and impact answers that never exceed the limit |

Later work covers the web view, document parsing, links between code and documents, and code health checks.
