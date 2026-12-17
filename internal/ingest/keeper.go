package ingest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/dhruvsoni-2001/kadi/internal/embed"
	"github.com/dhruvsoni-2001/kadi/internal/store"
)

// checkAgain is how long a check counts, so that a burst of questions doesn't
// look at every file each time.
const checkAgain = 200 * time.Millisecond

// Keeper keeps a graph up to date with its folder.
type Keeper struct {
	store  *store.Store
	model  *embed.Model
	folder string
	repo   string
	report func(error)

	mu      sync.Mutex
	running chan struct{} // closed when the current update ends; nil if none runs
	checked time.Time
	seen    string // the state of the folder at the last successful update
}

// NewKeeper returns a Keeper. The model can be nil. Problems that don't stop the
// Keeper go to report.
func NewKeeper(s *store.Store, model *embed.Model, folder, repo string, report func(error)) *Keeper {
	return &Keeper{store: s, model: model, folder: folder, repo: repo, report: report}
}

// Update indexes the folder if it changed. It waits for that up to wait, and
// says whether the graph is up to date. The work continues after that, until
// ctx ends, so ctx must outlive a single question.
func (k *Keeper) Update(ctx context.Context, wait time.Duration) bool {
	k.mu.Lock()
	if k.running == nil {
		if time.Since(k.checked) < checkAgain {
			k.mu.Unlock()
			return true
		}
		k.running = make(chan struct{})
		go k.update(ctx, k.running)
	}
	running := k.running
	k.mu.Unlock()
	select {
	case <-running:
	case <-ctx.Done():
	case <-time.After(wait):
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.running == nil && time.Since(k.checked) < wait+checkAgain
}

// Wait returns when no update is running. End the context of Update first.
func (k *Keeper) Wait() {
	k.mu.Lock()
	running := k.running
	k.mu.Unlock()
	if running != nil {
		<-running
	}
}

func (k *Keeper) update(ctx context.Context, done chan struct{}) {
	state, err := fingerprint(ctx, k.folder)
	if err == nil && state != k.seen {
		_, err = Run(ctx, k.store, k.model, k.folder, k.repo)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if err == nil {
		k.seen, k.checked = state, time.Now()
	} else if ctx.Err() == nil {
		k.report(err)
	}
	k.running = nil
	close(done)
}

// fingerprint changes when a file is added, removed or written.
func fingerprint(ctx context.Context, folder string) (string, error) {
	names, err := list(ctx, folder)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	for _, name := range names {
		info, err := os.Lstat(filepath.Join(folder, filepath.FromSlash(name)))
		if err != nil {
			continue // removed just now; the next check sees it
		}
		fmt.Fprintf(h, "%q %d %d\n", name, info.Size(), info.ModTime().UnixNano())
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
