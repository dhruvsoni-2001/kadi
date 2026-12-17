package store_test

import (
	"context"
	"crypto/rand"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/dhruvsoni-2001/kadi/internal/store"
)

// A login route is stored with its calls, then read back in the order they run.
func Example() {
	dir, err := os.MkdirTemp("", "kadi")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	key := make([]byte, store.KeySize)
	if _, err := rand.Read(key); err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(dir, "graph.db"), key)
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()

	err = s.ReplaceFiles(ctx, store.FileGraph{
		File: store.File{Repo: "shop", Path: "login.go", Language: "go"},
		Nodes: []store.Node{
			{Key: "login", Kind: "function", Name: "login", Entry: "route"},
			{Key: "findUser", Kind: "function", Name: "findUser"},
			{Key: "newToken", Kind: "function", Name: "newToken"},
		},
		Edges: []store.Edge{
			{Source: "login", Relation: store.Calls, Target: "findUser", Seq: 1, Line: 12},
			{Source: "login", Relation: store.Calls, Target: "newToken", Seq: 2, Line: 15, Condition: "password matches"},
			{Source: "login", Relation: store.Calls, Target: "closeRequest", Seq: 3, Line: 11, Timing: store.Deferred},
			{Source: "findUser", Relation: store.Calls, Target: "db.Query", Seq: 1, Line: 30},
		},
	})
	if err != nil {
		log.Fatal(err)
	}

	steps, _, err := s.Flow(ctx, "login", 5, 100)
	if err != nil {
		log.Fatal(err)
	}
	for i, step := range steps {
		fmt.Printf("%d. %s%s (line %d, %s)", i+1, strings.Repeat("  ", step.Depth-1), step.Call.Target, step.Call.Line, step.Call.Timing)
		if step.Call.Condition != "" {
			fmt.Printf(" if %s", step.Call.Condition)
		}
		if step.Node == nil {
			fmt.Print(" [not in the graph]")
		}
		fmt.Println()
	}
	// Output:
	// 1. findUser (line 12, now)
	// 2.   db.Query (line 30, now) [not in the graph]
	// 3. newToken (line 15, now) if password matches
	// 4. closeRequest (line 11, deferred) [not in the graph]
}
