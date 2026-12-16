# Running kadi

Set up Git, Go and a C compiler first, as the [README](../README.md#run-it-from-source) describes. Run every command below from the repository folder. They are the same on Windows and Linux.

## What works today

| Part | State |
|---|---|
| `kadi version` | Works |
| `kadi key create`, `key backup`, `key restore` | Work |
| Encrypted store (`internal/store`) | Works as a Go package. It has no command yet |
| Removing secrets and personal data (`internal/security/redact`) | Works as a Go package. It runs on your files once kadi can read them |
| Blocking outbound connections (`internal/security/netguard`) | Works as a Go package |
| Reading code, agent access, web view | Not built yet |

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

No other command uses the key yet.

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
