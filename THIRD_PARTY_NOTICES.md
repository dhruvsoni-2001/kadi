# Third-party notices

## Copied into this repository

| Files | Project | Version | Licence |
|---|---|---|---|
| `internal/store/sqlitevec/sqlite-vec.c`, `sqlite-vec.h` | [sqlite-vec](https://github.com/asg017/sqlite-vec) | 0.1.9 | MIT or Apache-2.0; [MIT text](internal/store/sqlitevec/LICENSE) |
| `internal/store/sqlitevec/sqlite3.h` | [SQLite](https://sqlite.org), as built by [SQLCipher](https://github.com/sqlcipher/sqlcipher) 4.15.0 | 3.53.0 | Public domain; SQLCipher changes are BSD-3-Clause, copyright ZETETIC LLC |
| `internal/web/page/lib/sigma.min.js` | [Sigma.js](https://www.sigmajs.org) | 4.1.2 | MIT; [text](internal/web/page/lib/sigma-LICENSE.txt) |
| `internal/web/page/lib/graphology.min.js` | [Graphology](https://graphology.github.io) | 0.26.0 | MIT; [text](internal/web/page/lib/graphology-LICENSE.txt) |
| `internal/web/page/lib/xterm.min.js`, `xterm.css` | [xterm.js](https://xtermjs.org) | 6.0.0 | MIT; [text](internal/web/page/lib/xterm-LICENSE.txt) |
| `internal/web/page/lib/xterm-addon-fit.min.js` | xterm.js, fit add-on | 0.11.0 | MIT; same authors |

The Sigma.js, Graphology and xterm.js files are the ready-made ones in their npm packages. They also contain [events](https://github.com/browserify/events) (MIT, copyright Joyent, Inc. and other Node contributors), and Sigma.js contains graphology-utils (MIT, same authors as Graphology).

The files are unchanged apart from line endings. When the database driver is updated, replace `sqlite3.h` with the driver's copy.

## Linked as Go modules

| Project | Licence |
|---|---|
| [WissCore/go-sqlcipher](https://github.com/WissCore/go-sqlcipher), including SQLCipher, SQLite, LibTomCrypt and go-sqlite3 | BSD-3-Clause, public domain and MIT |
| [go-tree-sitter](https://github.com/tree-sitter/go-tree-sitter) and the Go, JavaScript, Python and TypeScript grammars | MIT |
| [go-pointer](https://github.com/mattn/go-pointer) | MIT |
| [go-keyring](https://github.com/zalando/go-keyring) and [wincred](https://github.com/danieljoos/wincred) | MIT |
| [dbus](https://github.com/godbus/dbus) | BSD-2-Clause |
| [golang.org/x/sys](https://pkg.go.dev/golang.org/x/sys), x/oauth2, x/sync, x/text and x/time | BSD-3-Clause |
| [MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk) | Apache-2.0, older parts MIT |
| [jsonschema-go](https://github.com/google/jsonschema-go), [segmentio/encoding](https://github.com/segmentio/encoding) and [segmentio/asm](https://github.com/segmentio/asm) | MIT |
| [go-webview2](https://github.com/wailsapp/go-webview2), its loader only (Windows) | MIT |
| [uritemplate](https://github.com/yosida95/uritemplate) | BSD-3-Clause |

## Downloaded only when the user asks

| Project | Licence |
|---|---|
| [blink-code-16M-int8](https://huggingface.co/minishlab/blink-code-16M-int8) by Minish, the model for search by meaning | MIT |

Release packages must include the full licence text of each linked module.
