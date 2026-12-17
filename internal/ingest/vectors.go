package ingest

import (
	"context"
	"errors"
	"runtime"
	"sync"

	"github.com/dhruvsoni-2001/kadi/internal/embed"
	"github.com/dhruvsoni-2001/kadi/internal/store"
)

const vectorBatch = 2000 // vectors written in one transaction

// addVectors gives a vector to every node that has none. That covers new and
// changed nodes, a new model, and a run that was stopped halfway.
func addVectors(ctx context.Context, s *store.Store, model *embed.Model) (int, error) {
	if err := s.UseModel(ctx, model.Name(), model.Size()); err != nil {
		return 0, err
	}
	added := 0
	for attempt := 1; ; attempt++ {
		n, err := addMissing(ctx, s, model)
		added += n
		// Another kadi can replace nodes while this one works. Start again with
		// what is there now.
		if !errors.Is(err, store.ErrNotFound) || attempt == 3 {
			return added, err
		}
	}
}

func addMissing(ctx context.Context, s *store.Store, model *embed.Model) (int, error) {
	// A file's only text is its path, which a search by words already finds.
	nodes, err := s.WithoutVectors(ctx, "file")
	if err != nil {
		return 0, err
	}
	added := 0
	for start := 0; start < len(nodes); start += vectorBatch {
		if err := ctx.Err(); err != nil {
			return added, err
		}
		batch := nodes[start:min(start+vectorBatch, len(nodes))]
		made := make([][]float32, len(batch))
		next := make(chan int)
		var wait sync.WaitGroup
		for range runtime.GOMAXPROCS(0) {
			wait.Go(func() {
				for i := range next {
					made[i] = model.Encode(meaning(batch[i]))
				}
			})
		}
		for i := range batch {
			next <- i
		}
		close(next)
		wait.Wait()
		vectors := map[string][]float32{}
		for i, v := range made {
			if v != nil { // the model knows no word of it
				vectors[batch[i].Key] = v
			}
		}
		if err := s.SetVectors(ctx, model.Name(), vectors); err != nil {
			return added, err
		}
		added += len(vectors)
	}
	return added, nil
}

// meaning returns the text that stands for a node. Secrets were removed from it
// before it was stored.
func meaning(n store.Node) string {
	return store.SplitWords(n.Name) + "\n" + n.Signature + "\n" + n.Doc
}
