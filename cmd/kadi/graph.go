package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dhruvsoni-2001/kadi/internal/ingest"
	"github.com/dhruvsoni-2001/kadi/internal/mcp"
	"github.com/dhruvsoni-2001/kadi/internal/query"
	"github.com/dhruvsoni-2001/kadi/internal/security/keys"
	"github.com/dhruvsoni-2001/kadi/internal/store"
	"github.com/dhruvsoni-2001/kadi/internal/web"
)

// terminalTokens limits answers on the command line to a few hundred lines.
const terminalTokens = 10000

// graphCommand runs the commands that use a folder's graph. It returns errUsage
// for anything else.
func graphCommand(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	folder := flags.String("C", ".", "")
	all := flags.Bool("all", false, "")
	noBrowser := flags.Bool("no-browser", false, "")
	wait := flags.Bool("wait", false, "") // app: stay in this process
	if err := flags.Parse(args[1:]); err != nil {
		return errUsage
	}
	rest := flags.Args()
	if args[0] == "app" && len(rest) <= 1 {
		return startApp(ctx, strings.Join(rest, ""), *wait)
	}
	if args[0] == "index" && len(rest) == 1 {
		*folder, rest = rest[0], nil
	}

	words := strings.Join(rest, " ")
	about := map[string]func(*query.Engine) (query.Answer, error){
		"search": func(e *query.Engine) (_ query.Answer, err error) {
			if e.Model, err = loadModel(); err != nil {
				return query.Answer{}, err
			}
			return e.Search(ctx, words, nil, 0, terminalTokens)
		},
		"show":    func(e *query.Engine) (query.Answer, error) { return e.Read(ctx, words, 0, terminalTokens) },
		"flow":    func(e *query.Engine) (query.Answer, error) { return e.Flow(ctx, words, 0, *all, terminalTokens) },
		"callers": func(e *query.Engine) (query.Answer, error) { return e.Impact(ctx, words, terminalTokens) },
		"order":   func(e *query.Engine) (query.Answer, error) { return e.Order(ctx, words, terminalTokens) },
	}[args[0]]
	whole := map[string]func(*query.Engine) (query.Answer, error){
		"overview": func(e *query.Engine) (query.Answer, error) { return e.Overview(ctx, terminalTokens) },
		"entries":  func(e *query.Engine) (query.Answer, error) { return e.Entries(ctx, *all, terminalTokens) },
		"audit":    func(e *query.Engine) (query.Answer, error) { return audit(ctx, e.Store) },
	}[args[0]]
	switch {
	case about != nil && words != "":
		return ask(ctx, *folder, about, stdout)
	case whole != nil && words == "":
		return ask(ctx, *folder, whole, stdout)
	case args[0] == "index" && words == "":
		return index(ctx, *folder, stdout)
	case args[0] == "serve" && words == "":
		return serve(ctx, *folder, stderr)
	case args[0] == "view" && words == "":
		return view(ctx, *folder, !*noBrowser, stdout)
	}
	return errUsage
}

func ask(ctx context.Context, folder string, question func(*query.Engine) (query.Answer, error), stdout io.Writer) error {
	e, err := openNearest(ctx, folder)
	if err != nil {
		return err
	}
	answer, err := question(e)
	if err := errors.Join(err, e.Store.Close()); err != nil {
		return err
	}
	_, err = io.WriteString(stdout, answer.Text)
	return err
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

// open opens the graph of exactly this folder, creating an empty one if needed.
func open(ctx context.Context, folder string) (*query.Engine, error) {
	folder, err := realPath(folder)
	if err != nil {
		return nil, err
	}
	key, err := keys.Load()
	if err != nil {
		return nil, err
	}
	name, err := databasePath(folder)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return nil, err
	}
	s, err := store.Open(ctx, name, key)
	if err != nil {
		return nil, err
	}
	return &query.Engine{Store: s, Folder: folder}, nil
}

// openNearest opens the graph of folder, or of the nearest indexed folder above
// it.
func openNearest(ctx context.Context, folder string) (*query.Engine, error) {
	indexed, err := nearest(folder)
	if err != nil {
		return nil, err
	}
	if indexed == "" {
		return nil, fmt.Errorf("%s is not indexed yet; run: kadi index %s", folder, folder)
	}
	return open(ctx, indexed)
}

// nearest returns the nearest indexed folder at or above folder, or "".
func nearest(folder string) (string, error) {
	folder, err := realPath(folder)
	if err != nil {
		return "", err
	}
	for dir := folder; ; dir = filepath.Dir(dir) {
		name, err := databasePath(dir)
		if err != nil {
			return "", err
		}
		if _, err := os.Stat(name); err == nil {
			return dir, nil
		}
		if dir == filepath.Dir(dir) {
			return "", nil
		}
	}
}

func index(ctx context.Context, folder string, stdout io.Writer) error {
	model, err := loadModel()
	if err != nil {
		return err
	}
	e, err := open(ctx, folder)
	if err != nil {
		return err
	}
	start := time.Now()
	r, err := ingest.Run(ctx, e.Store, model, e.Folder, filepath.Base(e.Folder))
	if err := errors.Join(err, e.Store.Close()); err != nil {
		return err
	}
	meaning := "off; to turn it on, run: kadi model install"
	if model != nil {
		meaning = fmt.Sprintf("%d vectors made", r.Vectors)
	}
	_, err = fmt.Fprintf(stdout, `Indexed %s in %.1f seconds.
  files      %d (%d code, %d documents, %d web, %d skipped)
  contents   %d functions, %d nodes in total
  calls      %d (%d lead to code in this folder)
  changes    %d files written, %d removed
  redacted   %d secrets and personal details
  meaning    %s
`, e.Folder, time.Since(start).Seconds(), r.Files, r.Parsed, r.Documents, r.Web, r.Skipped, r.Functions, r.Nodes,
		r.Calls, r.Linked, r.Written, r.Deleted, r.Redacted, meaning)
	return err
}

// serve answers one agent on standard input and output. Nothing else may be
// written there, so messages go to stderr.
func serve(ctx context.Context, folder string, stderr io.Writer) error {
	model, err := loadModel()
	if err != nil {
		return err
	}
	e, err := open(ctx, folder)
	if err != nil {
		return err
	}
	e.Model = model
	// Updates must end before the store closes.
	ctx, stop := context.WithCancel(ctx)
	keeper := ingest.NewKeeper(e.Store, model, e.Folder, filepath.Base(e.Folder), func(err error) {
		fmt.Fprintln(stderr, "kadi:", err)
	})
	fmt.Fprintln(stderr, "kadi: serving", e.Folder)
	err = mcp.New(ctx, version, e, keeper).Run(ctx, &sdk.StdioTransport{})
	if ctx.Err() != nil {
		err = nil // stopped by the user
	}
	stop()
	keeper.Wait()
	return errors.Join(err, e.Store.Close())
}

// view shows the graph in the browser until the user stops it.
func view(ctx context.Context, folder string, browser bool, stdout io.Writer) error {
	model, err := loadModel()
	if err != nil {
		return err
	}
	e, err := openNearest(ctx, folder)
	if err != nil {
		return err
	}
	e.Model = model
	err = web.Run(ctx, e, filepath.Base(e.Folder), func(address string) {
		if browser && openBrowser(address) == nil {
			fmt.Fprintln(stdout, "Showing", e.Folder, "in your browser. If it doesn't open, use this address, which works once:")
		} else {
			fmt.Fprintln(stdout, "To see", e.Folder, "open this address, which works once:")
		}
		fmt.Fprintln(stdout, " ", address)
		fmt.Fprintln(stdout, "Press Ctrl+C to stop.")
	})
	return errors.Join(err, e.Store.Close())
}

func openBrowser(address string) error {
	var command *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		command = exec.Command("rundll32", "url.dll,FileProtocolHandler", address)
	case "darwin":
		command = exec.Command("open", address)
	default:
		command = exec.Command("xdg-open", address)
	}
	if err := command.Start(); err != nil {
		return err
	}
	go command.Wait() // only to clean up after it
	return nil
}

// audit checks the log of agent requests and shows the newest ones.
func audit(ctx context.Context, s *store.Store) (query.Answer, error) {
	head, err := s.VerifyAudit(ctx)
	if err != nil {
		return query.Answer{}, err
	}
	entries, err := s.AuditEntries(ctx, 20)
	if err != nil {
		return query.Answer{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d requests by agents. The log is complete and unchanged.\n", head.Entries)
	for _, e := range entries {
		fmt.Fprintf(&b, "%s  %s  %s %s  %s, about %d tokens\n", e.At.Local().Format(time.DateTime), e.Actor, e.Action, e.Request, e.Decision, e.Tokens)
	}
	return query.Answer{Text: b.String()}, nil
}
