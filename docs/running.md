# Running kadi

Set up Git, Go and a C compiler first, as the [README](../README.md#run-it-from-source) describes. Run every command below from the repository folder. They are the same on Windows and Linux.

## What works today

| Part | State |
|---|---|
| `kadi key`: create, back up and restore the key | Works |
| `kadi index`: read a folder of Go, JavaScript, TypeScript, Python, C, C++ or Java code, web routes and the requests that reach them, Prisma schemas, Markdown, and the links in HTML, CSS and SVG | Works. Other files are only listed, with their number of lines |
| `kadi overview`, `search`, `show`, `flow`, `callers`, `order`, `entries` | Work |
| `kadi app`: the same in a window, with AI agents in terminals | Works on 64-bit Windows |
| `kadi view`: explore the graph as a picture in your browser | Works |
| `kadi serve`: answer AI agents, and `kadi audit`: show what they asked | Work |
| Removing secrets and personal data before anything is stored | Works |
| Search by meaning | Optional. Turn it on with `kadi model install` |
| Blocking outbound connections (`internal/security/netguard`) | Works as a Go package |
| PDFs, tickets | Not built yet |

## Quick start
Build kadi as the README describes, create your key once, then index a folder. On Linux, use `./bin/kadi` instead of `.\bin\kadi.exe`.

```powershell
.\bin\kadi.exe key create
.\bin\kadi.exe key backup <file>
.\bin\kadi.exe index C:\path\to\your\code
cd C:\path\to\your\code
```

Then ask about it, using the full path to `kadi.exe` or after adding its folder to your `PATH`:

| Question | Command |
|---|---|
| Where can this code start? | `kadi entries` |
| What does this function run, in order? | `kadi flow main` |
| What could break if I change it? | `kadi callers Store.Open` |
| Which files load before this one? | `kadi order src/index.ts` |
| Where is the code or document about something? | `kadi search user login` |
| What is this, and what is it linked to? | `kadi show Store.Open` |
| What is in this folder? | `kadi overview` |

`flow` prints something like this:

```text
main.py  main.py:1
  1  login  main.py:3
    1.1  find_user  users.py:1
    1.2  greet  main.py:7  (if: user)
```

Run `kadi index` again after the code changes. It reads every file again, but only writes what changed.

- If several things have the same name, kadi lists their full names to choose from.
- Calls to libraries are hidden. Add `-all` after the command to show them.
- `-C <folder>` uses another folder than the current one.
- The database is in `%LocalAppData%\kadi` on Windows and `~/.cache/kadi` on Linux. It can always be built again from the code.

**What it can't know.** Kadi reads the code without running it. It can't follow calls that are only decided while the program runs, such as a call through a Go interface or a function chosen by name. It marks guesses as "a guess". In a Git repository it skips what Git ignores, and it always skips files over 1 MB.

## The desktop app
On 64-bit Windows, double-click `kadi.exe`, or run `kadi` without anything after it. `kadi app <folder>` opens a folder straight away.

1. The first time, the app offers to create your key and to save a copy of it.
2. Choose a folder. Kadi reads it, including all subfolders, and shows it as a picture. [See the graph](#see-the-graph) explains the picture.
3. Start an agent at the bottom of the window. It runs in that folder, in a terminal, and can already ask kadi.

| Agent | How kadi connects it |
|---|---|
| Claude Code | A settings file for this start only |
| Codex | Options for this start only |
| Gemini CLI | A settings file for this start only. Gemini refuses kadi until you trust the folder |
| OpenCode | Settings for this start only |
| Ollama | Starts Claude Code with the model that you choose. Models ending in `cloud` run on Ollama's servers |
| Terminal | PowerShell |

Claude Code, Gemini CLI and OpenCode were tested. Codex and Ollama were not yet.

- The app shows only agents that are installed, and never changes their own settings. They use your account, ask for permission by their own rules, and can do what they can do in any terminal, such as commits and pull requests.
- An agent sends what it reads to the company behind it, as always. Kadi itself sends nothing.
- A terminal keeps running when you open another folder. Closing the window ends the programs in its terminals.
- **Refresh** reads the folder again.
- To copy in a terminal, select text and press Ctrl+C. Ctrl+V pastes.

**What the window can reach.** There is no port or address, so no other program or website can open the page. The page can't connect to the internet. The window is drawn by Microsoft's WebView2 Runtime, which is part of Windows 11. It sends Microsoft basic diagnostic data about itself, and [apps can't turn that off](https://learn.microsoft.com/microsoft-edge/webview2/concepts/data-privacy). Kadi turns off its crash reports, because they could contain code. If this matters to you, use `kadi view` with a browser that you trust, or block `msedgewebview2.exe` in your firewall.

If the window doesn't open, `kadi app -wait` shows messages in the terminal.

**For developers.** Build with `-tags sqlite_fts5,kadi_debug` to get the developer tools in the window, and set `KADI_DEBUG_PORT` to drive it from a script. Never give such a build to others: the port gives any program on the computer full access to the window.

## See the graph
```powershell
cd C:\path\to\your\code
kadi view
```

This opens your browser with a picture of the indexed folder. It works without a model and without internet.

There are five views. Keys 1 to 5 switch between them.

| View | What it answers |
|---|---|
| Map | What is there, and how is it linked? |
| Layers | What builds on what? Each card uses cards below it |
| Running order | What runs first, next and last, and under which condition? |
| Size | Where is most of the code or text, and what is used most? |
| List | Everything in a table, sorted by name, lines, use or links |

**The sidebar** on the left shows the folders as a tree. The arrow opens a folder or file; the name also shows it on the map and in the details panel, and what you choose on the map is marked in the tree. The arrow keys move through it. The **Explorer** button or Ctrl+B hides it, and dragging its edge changes its width.

**On the map**
- **Folders, Files, Everything**, at the top of the sidebar, choose how much is open. Everything shows every function and document section at once.
- **Open:** choose a square with a number. An open folder or file is a circle around what is in it. Choose its name at the top of the panel to close it.
- **Come closer:** scroll to zoom, and drag to move. More names and facts appear as there is room. F shows everything again.
- **Shapes:** green circles are functions, purple diamonds are types, and orange circles are document sections. Lines have the colour of what they say: calls, imports or mentions. Choose one under Show in the sidebar to hide it.

**For any function or document**
- Choose it to see its comment, its code or text, and its links.
- **Play what it runs** walks through it step by step.
- **What could break** shows everything that uses it, directly or through others, up to four steps away.

**Search** finds anything, also in closed groups. **Refresh** reads the graph again. In the browser, run `kadi index` first if the code changed.

**Look** has light, dark and high contrast themes, stronger lines and larger text. On a dim screen, light or high contrast is easiest to read. In the browser, the choice counts until you close the page, because the address is new each time.

The map shows at most 1,200 things at once, or 6,000 with Everything. The rest of a group is one grey circle, such as "40 more".

**Who can see it.** Only a browser on this computer, while `kadi view` runs. The address works once, so it is useless to anyone who finds it later. Run `kadi view` again for a new one. The page can't change anything, loads nothing from the internet, and shows code with secrets removed. Press Ctrl+C to stop. On a computer without a browser, `kadi view -no-browser` only prints the address.

## Search by meaning
Without a model, `search` matches words: "login" finds `login`, but not `verifyPassword`. A small model adds matches that are close in meaning. The results of both are combined.

```powershell
.\bin\kadi.exe model install
.\bin\kadi.exe index C:\path\to\your\code
```

- `model install` downloads 18 MB once, from Hugging Face: [blink-code-16M-int8](https://huggingface.co/minishlab/blink-code-16M-int8) by Minish, under the MIT licence. It is a fixed version, and kadi refuses a file that isn't exactly the expected one. Nothing is downloaded unless you run this command.
- The model runs inside kadi on the processor. It needs no graphics card and no other program, and your code is never sent anywhere.
- Index each folder once after installing, and restart `kadi serve`. Later runs only handle what changed.
- Without internet, copy `model.safetensors` and `tokenizer.json` to the computer and run `kadi model add <folder>`. This also accepts other models in the Model2Vec format, if they use a BERT WordPiece tokenizer.
- To turn it off, delete the `model` folder next to the databases.

The model sees names, signatures, comments and document text, not the code inside a function. A function with an unclear name and no comment is still hard to find.

## Connect an AI agent
`kadi serve` answers agents through the Model Context Protocol (MCP), which Claude Code, Gemini CLI, Codex, Cursor and many others support. The agent starts it by itself; you only tell it the command. It works with your own account in that tool, and kadi itself sends nothing to the internet.

Use the full path to `kadi` and to your code.

**Claude Code**

```sh
claude mcp add kadi -- /path/to/kadi serve -C /path/to/code
```

**Tools that use a JSON file**, such as `.mcp.json` in a project for Claude Code, `.gemini/settings.json` for Gemini CLI or `.cursor/mcp.json` for Cursor:

```json
{
  "mcpServers": {
    "kadi": { "command": "/path/to/kadi", "args": ["serve", "-C", "/path/to/code"] }
  }
}
```

In JSON on Windows, write paths with `/` or `\\`. For several folders, add one entry for each.

**Approve it in Claude Code.** Servers from a project's `.mcp.json` wait for your approval, because a project could start any program this way:

1. Open a terminal in the folder with the `.mcp.json` file and run `claude`.
2. Claude Code asks about the new servers. Check that the command is your own `kadi`, and approve.
3. Run `claude mcp list`. Each kadi server should say it is connected, not "Pending approval".

If you refused by mistake, run `claude mcp reset-project-choices` in that folder and start again at step 1.

| Tool | What the agent can ask |
|---|---|
| `overview` | What is in the folder, and where does it start? |
| `search` | Where is something? |
| `read` | The text of one thing, with what it calls and what calls it |
| `flow` | What does this run, in order? |
| `impact` | What could break if this changes? |

- **Always current.** Kadi looks for changed files before each answer, so you don't need to run `kadi index`.
- **Token limit.** Answers stop at about 2,000 tokens unless the agent asks for another limit, up to 10,000. Kadi gives less detail, or says how to continue. It counts three bytes as one token, which is usually a little more than the real number.
- **Read only.** Agents can't change files or the graph.
- **Logged.** Each request is stored in the encrypted database. See the latest with `kadi audit`, which also checks that the log was not changed.
- **Secrets** are removed before the agent sees any text, with the limits described under [What redaction covers](#what-redaction-covers).
- **Files can contain instructions meant for agents.** Kadi removes characters that people can't see and tells the agent to treat file text as data. That lowers the risk but does not remove it, so keep your agent's own permission checks on.

## See the store in action
This stores a small login route, then prints its calls in the order they run:

```sh
go test -tags sqlite_fts5 -v -run Example ./internal/store
```

The test passes only if the output is exactly this:

```text
1. findUser (line 12, now)
2.   db.Query (line 30, now) [not in the graph]
3. newToken (line 15, now) if password matches
4. closeRequest (line 11, deferred) [not in the graph]
```

The code is in [example_test.go](../internal/store/example_test.go). It is the best place to learn how to use the store.

## Create your key
Your databases are encrypted with one key, kept in your system's password store: Credential Manager on Windows, or the Secret Service (such as GNOME Keyring) on Linux.

```sh
go run -tags sqlite_fts5 ./cmd/kadi key create
go run -tags sqlite_fts5 ./cmd/kadi key backup <file>
```

- **Back the key up straight away.** Without it, your databases can't be opened.
- The backup file is not encrypted. Anyone who has it can open your databases, so keep it offline or in a password manager, and never in a repository.
- `key restore <file>` loads the key on a new computer. `create`, `backup` and `restore` never replace an existing key or file.
- On a computer without a password store, such as a Linux server, set the environment variable `KADI_KEY` to the 64-character key instead. It is used before the password store.

Every command that reads or writes a graph needs the key.

## What redaction covers
- **Secrets:** private keys, common service tokens, passwords in URLs, and values given to names such as `password`, `secret`, `token` or `api_key`.
- **Personal data:** email addresses, payment cards, US social security numbers, Aadhaar numbers, and phone numbers that start with a country code.

Each one is replaced by a label such as `[REDACTED:github-token:1]`, and line numbers stay the same.

Redaction follows patterns, so it can miss a secret that has no known format and no telling name. It does not find names or postal addresses. It can also remove harmless values that look like secrets. Don't rely on it as your only protection.

## Run the tests

| To run | Command |
|---|---|
| Everything | `go test -tags sqlite_fts5 ./...` |
| Everything, with checks for concurrency bugs | `go test -tags sqlite_fts5 -race ./...` |
| Only the store | `go test -tags sqlite_fts5 ./internal/store` |
| Only security | `go test -tags sqlite_fts5 ./internal/security/...` |
| One test | `go test -tags sqlite_fts5 -v -run TestFlowFollowsRunningOrder ./internal/store` |
| Speed | `go test -tags sqlite_fts5 -run "^$" -bench . ./internal/...` |

Lines such as `hmac check failed` are expected, because some tests use a wrong key on purpose.

The tests never touch your real key. The store's speed tests use 10,000 nodes, 25,000 edges and 384-number vectors. Results depend heavily on the computer and on what else it is doing.

## About the database
- It is one file, encrypted with a 32-byte random key. **If the key is lost, the data can't be recovered.**
- While it is open, two more files can appear next to it, ending in `-wal` and `-shm`. They belong to the database, so don't delete them.
- To copy a database that is in use, call `Store.Backup` instead of copying the file. The backup is encrypted with the same key. To restore it, open it.
- `kadi key` creates and backs up the key, as described above.
