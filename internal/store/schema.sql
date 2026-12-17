CREATE TABLE files (
    id       INTEGER PRIMARY KEY,
    repo     TEXT NOT NULL,
    path     TEXT NOT NULL,
    hash     TEXT NOT NULL,
    language TEXT NOT NULL,
    size     INTEGER NOT NULL,
    level    INTEGER NOT NULL,
    UNIQUE (repo, path)
) STRICT;

CREATE TABLE nodes (
    id             INTEGER PRIMARY KEY,
    file_id        INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    key            TEXT NOT NULL UNIQUE,
    kind           TEXT NOT NULL,
    name           TEXT NOT NULL,
    qualified_name TEXT NOT NULL,
    signature      TEXT NOT NULL,
    doc            TEXT NOT NULL,
    start_line     INTEGER NOT NULL,
    end_line       INTEGER NOT NULL,
    entry          TEXT NOT NULL,
    words          TEXT NOT NULL
) STRICT;

CREATE INDEX nodes_file ON nodes(file_id);
CREATE INDEX nodes_name ON nodes(name);
CREATE INDEX nodes_entry ON nodes(entry) WHERE entry <> '';

-- One row for each place a relationship is written, so order is kept.
-- target_key is not a foreign key: links into a file must survive while that
-- file is indexed again, and links to unknown code stay visible as unresolved.
CREATE TABLE edges (
    id         INTEGER PRIMARY KEY,
    source_id  INTEGER NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    relation   TEXT NOT NULL,
    target_key TEXT NOT NULL,
    seq        INTEGER NOT NULL,
    line       INTEGER NOT NULL,
    col        INTEGER NOT NULL,
    condition  TEXT NOT NULL,
    in_loop    INTEGER NOT NULL CHECK (in_loop IN (0, 1)),
    timing     TEXT NOT NULL CHECK (timing IN ('now', 'deferred', 'concurrent', 'callback')),
    certainty  TEXT NOT NULL CHECK (certainty IN ('certain', 'possible', 'observed')),
    method     TEXT NOT NULL
) STRICT;

CREATE INDEX edges_source ON edges(source_id, relation, seq);
CREATE INDEX edges_target ON edges(target_key, relation);

-- Filled and emptied in write.go, once per batch. Triggers would do it for every
-- row, which is about twenty times slower.
CREATE VIRTUAL TABLE node_search USING fts5(
    name, qualified_name, words, signature, doc,
    content = 'nodes', content_rowid = 'id',
    tokenize = 'porter unicode61'
);

-- Describes the node_vectors table, which is created with the first vectors
-- because its size depends on the embedding model.
CREATE TABLE vector_model (
    id   INTEGER PRIMARY KEY CHECK (id = 1),
    name TEXT NOT NULL,
    size INTEGER NOT NULL
) STRICT;

CREATE TABLE audit (
    id       INTEGER PRIMARY KEY AUTOINCREMENT,
    at       TEXT NOT NULL,
    actor    TEXT NOT NULL,
    action   TEXT NOT NULL,
    request  TEXT NOT NULL,
    decision TEXT NOT NULL,
    nodes    INTEGER NOT NULL,
    tokens   INTEGER NOT NULL,
    previous TEXT NOT NULL,
    hash     TEXT NOT NULL
) STRICT;

CREATE TRIGGER audit_no_update BEFORE UPDATE ON audit BEGIN
    SELECT RAISE(ABORT, 'audit entries cannot be changed');
END;

CREATE TRIGGER audit_no_delete BEFORE DELETE ON audit BEGIN
    SELECT RAISE(ABORT, 'audit entries cannot be deleted');
END;
