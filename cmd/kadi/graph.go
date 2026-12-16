package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dhruvsoni-2001/kadi/internal/ingest"
	"github.com/dhruvsoni-2001/kadi/internal/security/keys"
	"github.com/dhruvsoni-2001/kadi/internal/store"
)

const (
	flowDepth    = 6
	callersDepth = 4
	maxLines     = 200
)

// graphCommand runs the commands that use a folder's graph. It returns errUsage
// for anything else.
func graphCommand(ctx context.Context, args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	folder := flags.String("C", ".", "")
	all := flags.Bool("all", false, "")
	if err := flags.Parse(args[1:]); err != nil {
		return errUsage
	}
	rest := flags.Args()
	if args[0] == "index" {
		if len(rest) > 1 {
			return errUsage
		}
		if len(rest) == 1 {
			*folder = rest[0]
		}
		return index(ctx, *folder, stdout)
	}
	if args[0] == "entries" && len(rest) != 0 || args[0] != "entries" && len(rest) == 0 {
		return errUsage
	}
	run := map[string]func(*store.Store) error{
		"entries": func(s *store.Store) error { return entries(ctx, s, *all, stdout) },
		"search":  func(s *store.Store) error { return search(ctx, s, strings.Join(rest, " "), stdout) },
		"flow":    func(s *store.Store) error { return flow(ctx, s, rest[0], *all, stdout) },
		"callers": func(s *store.Store) error { return callers(ctx, s, rest[0], stdout) },
		"order":   func(s *store.Store) error { return order(ctx, s, rest[0], stdout) },
	}[args[0]]
	if run == nil {
		return errUsage
	}
	s, err := openGraph(ctx, *folder)
	if err != nil {
		return err
	}
	return errors.Join(run(s), s.Close())
}

// databasePath returns where the graph of a folder is kept: in the user's local
// data, because it can be built again and shouldn't end up in a repository.
func databasePath(folder string) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	id := folder
	if filepath.Separator == '\\' {
		id = strings.ToLower(id) // Windows ignores case in paths
	}
	sum := sha256.Sum256([]byte(id))
	return filepath.Join(cache, "kadi", filepath.Base(folder)+"-"+hex.EncodeToString(sum[:4])+".db"), nil
}

func realPath(folder string) (string, error) {
	folder, err := filepath.Abs(folder)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(folder)
}

func index(ctx context.Context, folder string, stdout io.Writer) error {
	folder, err := realPath(folder)
	if err != nil {
		return err
	}
	key, err := keys.Load()
	if err != nil {
		return err
	}
	name, err := databasePath(folder)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	s, err := store.Open(ctx, name, key)
	if err != nil {
		return err
	}
	start := time.Now()
	r, err := ingest.Run(ctx, s, folder, filepath.Base(folder))
	if err := errors.Join(err, s.Close()); err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, `Indexed %s in %.1f seconds.
  files      %d (%d code, %d skipped)
  functions  %d
  calls      %d (%d lead to code in this folder)
  changes    %d files written, %d removed
  redacted   %d secrets and personal details
`, folder, time.Since(start).Seconds(), r.Files, r.Parsed, r.Skipped, r.Functions, r.Calls, r.Linked, r.Written, r.Deleted, r.Redacted)
	return err
}

// openGraph opens the graph of folder, or of the nearest indexed folder above it.
func openGraph(ctx context.Context, folder string) (*store.Store, error) {
	folder, err := realPath(folder)
	if err != nil {
		return nil, err
	}
	for dir := folder; ; dir = filepath.Dir(dir) {
		name, err := databasePath(dir)
		if err != nil {
			return nil, err
		}
		if _, err := os.Stat(name); err == nil {
			key, err := keys.Load()
			if err != nil {
				return nil, err
			}
			return store.Open(ctx, name, key)
		}
		if dir == filepath.Dir(dir) {
			return nil, fmt.Errorf("%s is not indexed yet; run: kadi index %s", folder, folder)
		}
	}
}

// find returns the only node that name refers to. It can be a name such as Open,
// a longer one such as Store.Open, or a full key.
func find(ctx context.Context, s *store.Store, name string, kinds ...string) (store.Node, error) {
	if n, err := s.Node(ctx, name); err == nil {
		return n, nil
	}
	// The last part is the file's name in src/main.go, but the method's in Store.Open.
	var nodes []store.Node
	for _, separator := range []string{"/", "."} {
		named, err := s.Named(ctx, name[strings.LastIndex(name, separator)+1:])
		if err != nil {
			return store.Node{}, err
		}
		for _, n := range named {
			if slices.Contains(kinds, n.Kind) && (n.Name == name || n.QualifiedName == name || strings.HasSuffix(n.QualifiedName, "/"+name)) &&
				!slices.Contains(nodes, n) {
				nodes = append(nodes, n)
			}
		}
	}
	// A complete name beats the end of a longer one.
	whole := slices.DeleteFunc(slices.Clone(nodes), func(n store.Node) bool { return n.QualifiedName != name })
	if len(whole) == 1 {
		nodes = whole
	}
	switch len(nodes) {
	case 0:
		return store.Node{}, fmt.Errorf("nothing is named %q; try: kadi search %s", name, name)
	case 1:
		return nodes[0], nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d things are named %q. Use one of these:", len(nodes), name)
	for _, n := range nodes[:min(len(nodes), 20)] {
		b.WriteString("\n  " + n.Key)
	}
	if len(nodes) > 20 {
		b.WriteString("\n  ...")
	}
	return store.Node{}, errors.New(b.String())
}

func place(n store.Node) string {
	if n.StartLine == 0 {
		return n.Path
	}
	return fmt.Sprintf("%s:%d", n.Path, n.StartLine)
}

func search(ctx context.Context, s *store.Store, text string, stdout io.Writer) error {
	results, err := s.Search(ctx, store.Query{Text: text})
	if err != nil {
		return err
	}
	if len(results) == 0 {
		return fmt.Errorf("nothing matches %q", text)
	}
	for _, r := range results {
		doc, _, _ := strings.Cut(r.Node.Doc, "\n")
		fmt.Fprintf(stdout, "%-10s %-35s %s\n", r.Node.Kind, r.Node.QualifiedName, place(r.Node))
		if doc != "" {
			fmt.Fprintf(stdout, "           %s\n", doc)
		}
	}
	return nil
}

func entries(ctx context.Context, s *store.Store, tests bool, stdout io.Writer) error {
	nodes, err := s.EntryPoints(ctx, "")
	if err != nil {
		return err
	}
	hidden := 0
	for _, n := range nodes {
		if n.Entry == "test" && !tests {
			hidden++
			continue
		}
		fmt.Fprintf(stdout, "%-6s %-35s %s\n", n.Entry, n.QualifiedName, place(n))
	}
	if hidden > 0 {
		fmt.Fprintf(stdout, "%d tests are hidden. To show them, add -all.\n", hidden)
	}
	return nil
}

func flow(ctx context.Context, s *store.Store, name string, all bool, stdout io.Writer) error {
	start, err := find(ctx, s, name, "function", "method", "file")
	if err != nil {
		return err
	}
	steps, truncated, err := s.Flow(ctx, start.Key, flowDepth, 5000)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s  %s\n", start.QualifiedName, place(start))
	// Steps are numbered at each level, as in 2.1.3.
	numbers := make([]int, flowDepth+2)
	shown, hidden := 0, 0
	for _, step := range steps {
		if step.Node == nil && !all {
			hidden++
			continue
		}
		if shown == maxLines {
			truncated = true
			break
		}
		shown++
		numbers[step.Depth]++
		clear(numbers[step.Depth+1:])
		label := strings.Trim(strings.Join(strings.Fields(fmt.Sprint(numbers[1:step.Depth+1])), "."), "[]")
		what, where := step.Call.Target, "outside this folder"
		if step.Node != nil {
			what, where = step.Node.QualifiedName, place(*step.Node)
		}
		fmt.Fprintf(stdout, "%s%s  %s  %s%s\n", strings.Repeat("  ", step.Depth), label, what, where, notes(step))
	}
	if hidden > 0 {
		fmt.Fprintf(stdout, "%d calls to libraries or unknown code are hidden. To show them, add -all.\n", hidden)
	}
	if truncated {
		fmt.Fprintln(stdout, "There is more. Start from one of the functions above to see it.")
	}
	return nil
}

func notes(step store.Step) string {
	var list []string
	switch step.Call.Timing {
	case store.Deferred:
		list = append(list, "at the end")
	case store.Concurrent:
		list = append(list, "at the same time")
	case store.Callback:
		list = append(list, "only if called back")
	}
	if step.Call.InLoop {
		list = append(list, "repeats")
	}
	if step.Call.Condition != "" {
		list = append(list, "if: "+step.Call.Condition)
	}
	if step.Call.Certainty == store.Possible && step.Call.Timing != store.Callback {
		list = append(list, "a guess")
	}
	if step.Repeated {
		list = append(list, "shown above")
	}
	if len(list) == 0 {
		return ""
	}
	return "  (" + strings.Join(list, "; ") + ")"
}

func callers(ctx context.Context, s *store.Store, name string, stdout io.Writer) error {
	n, err := find(ctx, s, name, "function", "method", "class")
	if err != nil {
		return err
	}
	found, truncated, err := s.Reach(ctx, n.Key, store.In, callersDepth, maxLines, store.Calls)
	if err != nil {
		return err
	}
	if len(found) == 0 {
		fmt.Fprintf(stdout, "Nothing in this folder calls %s, as far as kadi can see.\n", n.QualifiedName)
		return nil
	}
	fmt.Fprintf(stdout, "Changing %s  %s  can affect:\n", n.QualifiedName, place(n))
	slices.SortStableFunc(found, func(a, b store.Reached) int { return cmp.Compare(a.Distance, b.Distance) })
	for _, r := range found {
		fmt.Fprintf(stdout, "  %d  %-35s %s\n", r.Distance, r.Node.QualifiedName, place(r.Node))
	}
	fmt.Fprintln(stdout, "The number is how many calls away it is.")
	if truncated {
		fmt.Fprintf(stdout, "Only the first %d are shown.\n", maxLines)
	}
	return nil
}

func order(ctx context.Context, s *store.Store, name string, stdout io.Writer) error {
	n, err := find(ctx, s, filepath.ToSlash(name), "file")
	if err != nil {
		return err
	}
	loaded, err := s.LoadOrder(ctx, n.Key, 5000)
	if err != nil {
		return err
	}
	for i, l := range loaded {
		note := ""
		if l.Cycle {
			note = "  (part of a circle of imports)"
		}
		fmt.Fprintf(stdout, "%3d  %s%s\n", i+1, l.Node.Path, note)
	}
	return nil
}
