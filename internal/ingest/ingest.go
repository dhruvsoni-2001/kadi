// Package ingest reads a folder, removes secrets from its files, and stores the
// graph of its code.
package ingest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/dhruvsoni-2001/kadi/internal/parser/code"
	"github.com/dhruvsoni-2001/kadi/internal/security/redact"
	"github.com/dhruvsoni-2001/kadi/internal/store"
)

const (
	maxFileSize = 1 << 20 // larger files are mostly generated
	batchSize   = 500     // files written in one transaction
)

// skippedFolders hold code from others or generated files. They matter only
// outside Git repositories, where nothing says what to ignore.
var skippedFolders = []string{"node_modules", "vendor", "dist", "build", "target", "venv", "__pycache__", "bin", "obj"}

// Result says what Run did.
type Result struct {
	Files     int // files found
	Parsed    int // of which code that kadi understands
	Skipped   int // too large, not text, or not readable
	Written   int // new or changed
	Deleted   int
	Redacted  int // values removed
	Functions int
	Calls     int
	Linked    int // calls whose target is in this folder
}

// Run stores the graph of everything in the folder root under the name repo.
// Every file is read each time, because a change in one file can change what a
// call in another refers to. Only files whose graph changed are written.
func Run(ctx context.Context, s *store.Store, root, repo string) (Result, error) {
	r, err := run(ctx, s, root, repo)
	if err != nil {
		return Result{}, fmt.Errorf("index %s: %w", root, err)
	}
	return r, nil
}

func run(ctx context.Context, s *store.Store, root, repo string) (Result, error) {
	names, err := list(ctx, root)
	if err != nil {
		return Result{}, err
	}
	files, err := readAll(ctx, root, names)
	if err != nil {
		return Result{}, err
	}

	result := Result{Files: len(names)}
	var parsed []*code.File
	modules := map[string]string{}
	for i, f := range files {
		switch {
		case f.skipped:
			result.Skipped++
			continue
		case f.code != nil:
			result.Parsed++
			parsed = append(parsed, f.code)
		}
		result.Redacted += f.redacted
		if f.module != "" {
			modules[path.Dir(names[i])] = f.module
		}
	}
	graphs := map[string]store.FileGraph{}
	inside := map[string]bool{}
	for _, g := range code.Link(repo, parsed, modules) {
		graphs[g.File.Path] = g
		for _, n := range g.Nodes {
			inside[n.Key] = true
			if n.Kind == "function" || n.Kind == "method" {
				result.Functions++
			}
		}
	}

	stored, err := s.FileHashes(ctx, repo)
	if err != nil {
		return Result{}, err
	}
	var batch []store.FileGraph
	for i, f := range files {
		if f.skipped {
			continue
		}
		g, ok := graphs[names[i]]
		if !ok {
			g = plainFile(repo, names[i])
		}
		g.File.Size = f.size
		for _, e := range g.Edges {
			if e.Relation == store.Calls {
				result.Calls++
				if inside[e.Target] {
					result.Linked++
				}
			}
		}
		if g.File.Hash, err = hash(g); err != nil {
			return Result{}, err
		}
		old, known := stored[names[i]]
		delete(stored, names[i])
		if known && old == g.File.Hash {
			continue
		}
		result.Written++
		if batch = append(batch, g); len(batch) == batchSize {
			if err := s.ReplaceFiles(ctx, batch...); err != nil {
				return Result{}, err
			}
			batch = nil
		}
	}
	if len(batch) > 0 {
		if err := s.ReplaceFiles(ctx, batch...); err != nil {
			return Result{}, err
		}
	}
	for name := range stored { // no longer in the folder
		if err := s.DeleteFile(ctx, repo, name); err != nil {
			return Result{}, err
		}
		result.Deleted++
	}
	return result, nil
}

// hash covers everything that is stored, so any difference causes a write.
func hash(g store.FileGraph) (string, error) {
	g.File.Hash = ""
	data, err := json.Marshal(g)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// plainFile is the graph of a file that kadi can't look into yet.
func plainFile(repo, name string) store.FileGraph {
	return store.FileGraph{
		File: store.File{Repo: repo, Path: name, Language: strings.TrimPrefix(path.Ext(name), ".")},
		Nodes: []store.Node{{
			Key: code.FileKey(repo, name), Kind: "file", Name: path.Base(name), QualifiedName: name, Signature: name,
		}},
	}
}

type file struct {
	size     int64
	code     *code.File
	module   string // from go.mod
	redacted int
	skipped  bool
}

// readAll reads and parses files on all processors.
func readAll(ctx context.Context, root string, names []string) ([]file, error) {
	// Opening files through a Root keeps links from leading outside the folder.
	folder, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer folder.Close()
	files := make([]file, len(names))
	next := make(chan int)
	var wait sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wait.Go(func() {
			for i := range next {
				files[i] = read(folder, names[i])
			}
		})
	}
	for i := range names {
		if ctx.Err() != nil {
			break
		}
		next <- i
	}
	close(next)
	wait.Wait()
	return files, ctx.Err()
}

func read(folder *os.Root, name string) file {
	skipped := file{skipped: true}
	info, err := folder.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxFileSize {
		return skipped
	}
	f, err := folder.Open(name)
	if err != nil {
		return skipped
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil || len(data) > maxFileSize || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return skipped
	}
	result := file{size: int64(len(data))}
	if path.Base(name) == "go.mod" {
		for line := range strings.Lines(string(data)) {
			if module, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
				result.module = strings.Trim(strings.TrimSpace(module), `"`)
				break
			}
		}
	}
	if code.Language(name) == "" {
		return result // nothing from its text is stored
	}
	text, findings := redact.Text(name, string(data), redact.Options{})
	result.redacted = len(findings)
	if result.code, err = code.Parse(name, text); err != nil {
		return skipped
	}
	return result
}

// list returns the files in root, with forward slashes, in a fixed order. In a
// Git repository, it leaves out what Git ignores.
func list(ctx context.Context, root string) ([]string, error) {
	if info, err := os.Stat(root); err != nil {
		return nil, err
	} else if !info.IsDir() {
		return nil, errors.New("not a folder")
	}
	// A repository's own settings could make Git start a program. Turn that off.
	cmd := exec.CommandContext(ctx, "git", "-c", "core.fsmonitor=false", "ls-files", "-z",
		"--cached", "--others", "--exclude-standard")
	cmd.Dir = root
	if out, err := cmd.Output(); err == nil {
		names := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
		slices.Sort(names)
		names = slices.Compact(names) // a file with a conflict is listed several times
		return slices.DeleteFunc(names, func(name string) bool {
			_, err := os.Lstat(filepath.Join(root, filepath.FromSlash(name)))
			return name == "" || err != nil // deleted, but still known to Git
		}), nil
	}
	var names []string
	err := filepath.WalkDir(root, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name != root && (strings.HasPrefix(d.Name(), ".") || slices.Contains(skippedFolders, d.Name())) {
				return filepath.SkipDir
			}
			return ctx.Err()
		}
		relative, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		names = append(names, filepath.ToSlash(relative))
		return nil
	})
	slices.Sort(names)
	return names, err
}
