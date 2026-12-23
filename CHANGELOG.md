# Changelog

Notable changes to kadi, newest first.

## Unreleased

### Added
- A sidebar on the left with the folders as a tree, opened one folder or file at a time. Choosing something there shows it on the map and in the details panel, and what is chosen on the map is marked in the tree. It works with the arrow keys, hides with the Explorer button or Ctrl+B, and its width can be changed. Folders, Files, Everything and the show-or-hide buttons moved into it, off the map.
- On the map, a line can be chosen: the panel says what runs from one place to the other, such as "From src to backend: 226 calls". "Follow its threads", on a line, a thing or a group, lights every line that leads to it and away from it, step by step: lines in are cyan, lines out are yellow, and the colour fades with distance. The panel lists where it comes from and where it leads.
- Web routes and databases join the graph, so a request can be followed from the page that sends it to the table it changes.
  - Routes are nodes of their own, such as `POST /auth/login`, that call the function handling them. kadi reads NestJS controllers (with `setGlobalPrefix`), Next.js `route.ts` files and `pages/api`, Express (`app.get("/x", handler)`), FastAPI and Flask. Handlers are listed where the code can start.
  - A request through `fetch`, `axios.post` and the like links to the route with the same method and address. So does a call to your own function that passes the address on, such as `backendFetch("/auth/login", { method: "POST" })`, including the base address it adds. Parts like `:id`, `[id]`, `{id}` and `${id}` match any value. These links are marked possible, as the real address comes from settings. Addresses on other computers, and paths kadi can't work out, are left unlinked rather than guessed.
  - `schema.prisma` is read: models become tables, linked to the database and to the tables they point to. `prisma.user.findUnique()` links to the `User` table. The database's address is never stored, only the name of the setting that holds it.
  - `kadi show` and the details panel list "Stored in", "Holds", "References" and "Referenced by". Changing a table shows the code that uses it.
- Java code is read: classes, interfaces, enums, records and annotations, with nested classes such as `Outer.Inner`, their methods and constructors, and the calls between them in running order, including lambdas, method references such as `Order::total` and `switch` cases. Imports link files: `import a.b.C` finds the file of `C`, `import a.b.*` the package, and classes of the same package need no import. Spring routes (`@RequestMapping`, `@GetMapping` and the rest) and JAX-RS routes (`@Path`, `@GET`) join the requests that reach them. `public static void main` is where a program starts, and a method marked `@Test` is a test.
- C and C++ code is read: functions, methods, classes, structs, unions, enums and function-like macros, and the calls between them in running order. `#include` links files, found next to the file, in the folders above it and their `include` and `src` folders. A method defined outside its class, such as `Circle::area` in another file, joins its class. A comment on a declaration in a header describes the function defined elsewhere. `main` is where a program starts. A `.h` file is read as C++ when it holds C++.
- HTML, CSS and SVG files are read for what they load (scripts, style sheets, images, fonts, `@import`, `url()`) and the pages they link to. Layers and the load order show websites. Addresses on the web are left out, and an address from the top of the site or a folder's `index.html` is marked as a guess.
- Files that kadi can't read show their number of lines, and appear in Size.
- The details panel can be hidden with the Details button or the D key, and made wider or narrower by dragging its edge or with the arrow keys on it. Double-click the edge for the usual width. The choice is kept.
- Folder and file cards in Layers have an Open button. Double-click opens them too.

### Changed
- Closing the desktop app while programs still run in its terminals asks in a dialog that matches the app. It names the programs, keeps "Keep working" focused, closes on Esc, and offers "Don't ask again", which Look can turn back on. Closing one terminal asks the same way. If the page can't answer, Windows asks as before.

## 0.1.0 (2026-12-18)

The first release: an encrypted, local knowledge graph of your code and documents, with a browser view, a Windows desktop app and an MCP server for AI agents.

### Added
- Back and Forward buttons. Alt+Left, Alt+Right, the mouse's side buttons and the browser's own buttons work too. Going back restores the view, what was open, the choice, the panel and the place on the map.
- A desktop app for 64-bit Windows: double-click `kadi.exe` or run `kadi app`. It opens folders, shows the graph, and runs Claude Code, Codex, Gemini CLI, OpenCode, Ollama or a shell in terminals, with the agents already connected to kadi.
- `kadi view` shows the graph in the browser, in five views: a map, layers, running order, size and a list. The map opens folders, files or everything at once, and shows what could break if something changes.
- Light, dark and high contrast themes, stronger lines and larger text.
- Search by meaning, with a small model that runs inside kadi. `kadi model install` downloads it, and `kadi model add` takes it from a folder. Without a model, search matches words as before.
- Search ignores filler words such as "the" and "how", and is faster when limited to some kinds.
- Minified JavaScript (`.min.js`) is listed but not read.
- `kadi serve` answers AI agents through the Model Context Protocol, with five read-only tools, a token limit on every answer and a log of each request. `kadi audit` shows and checks the log.
- Markdown documents are indexed by section and linked to the files and code they mention.
- `kadi show` and `kadi overview`.
- `kadi index` reads Go, JavaScript, TypeScript and Python code, with secrets removed first. `search`, `flow`, `callers`, `order` and `entries` answer questions about it.
- `kadi key create`, `key backup` and `key restore`. The key is kept in the system's password store.
- Redaction of secrets and personal data, and an HTTP client that blocks outbound connections unless they are allowed. Both are Go packages that later modules will use.
- Encrypted graph store: keyword and vector search, callers and paths, calls in running order, load order, backups and a tamper-evident audit log. It is a Go package only, with no command yet.
- Project overview, architecture, contributor rules and security policy.
- Apache License 2.0.
- Build foundation: Go module, tests proving that SQLCipher, FTS5, sqlite-vec and Tree-sitter work together, and CI for Windows and Linux.

### Fixed
- The map follows the window size: resizing keeps what was in view in view, a tall or narrow window gets a layout made for it, and the header, panels and legend fit small widths.
