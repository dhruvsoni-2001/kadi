# Running kadi

Set up Git, Go and a C compiler first, as the [README](../README.md#run-it-from-source) describes. Run every command below from the repository folder. They are the same on Windows and Linux.

## What works today

| Part | State |
|---|---|
| `kadi version` | Works |
| Encrypted store (`internal/store`) | Works as a Go package. It has no command yet |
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

## Run the tests

| To run | Command |
|---|---|
| Everything | `go test -tags sqlite_fts5 ./...` |
| Everything, with checks for concurrency bugs | `go test -tags sqlite_fts5 -race ./...` |
| Only the store | `go test -tags sqlite_fts5 ./internal/store` |
| One test | `go test -tags sqlite_fts5 -v -run TestFlowFollowsRunningOrder ./internal/store` |
| Speed | `go test -tags sqlite_fts5 -run "^$" -bench . ./internal/store` |

Lines such as `hmac check failed` are expected, because some tests use a wrong key on purpose.

The speed tests use 10,000 nodes, 25,000 edges and 384-number vectors. Results depend heavily on the computer and on what else it is doing.

## About the database
- It is one file, encrypted with a 32-byte random key. **If the key is lost, the data can't be recovered.**
- While it is open, two more files can appear next to it, ending in `-wal` and `-shm`. They belong to the database, so don't delete them.
- To copy a database that is in use, call `Store.Backup` instead of copying the file. The backup is encrypted with the same key. To restore it, open it.
- Kadi does not create or keep keys yet. That comes with the security module.
