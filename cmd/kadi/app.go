package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/dhruvsoni-2001/kadi/internal/app"
	"github.com/dhruvsoni-2001/kadi/internal/ingest"
	"github.com/dhruvsoni-2001/kadi/internal/query"
)

// startApp opens the desktop app. Unless wait is set, the window gets its own
// process, so that the terminal is free again and can be closed.
func startApp(ctx context.Context, folder string, wait bool) error {
	if !app.Supported {
		return app.ErrUnsupported
	}
	if folder != "" {
		var err error
		if folder, err = realPath(folder); err != nil {
			return err
		}
		if info, err := os.Stat(folder); err != nil {
			return err
		} else if !info.IsDir() {
			return errors.New(folder + " is not a folder")
		}
	}
	program, err := os.Executable()
	if err != nil {
		return err
	}
	if !wait {
		args := []string{"app", "-wait"}
		if folder != "" {
			args = append(args, folder)
		}
		return app.Detach(program, args)
	}

	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	options := app.Options{Folder: folder, Data: filepath.Join(cache, "kadi", "app"), Program: program, Open: openForApp, Index: indexForApp}
	if folder == "" {
		// Started inside an indexed folder: offer that one first.
		if options.Suggest, err = nearest("."); err != nil {
			return err
		}
	}
	return app.Report(app.Run(ctx, options))
}

func openForApp(ctx context.Context, folder string) (*query.Engine, bool, error) {
	folder, err := realPath(folder)
	if err != nil {
		return nil, false, err
	}
	model, err := loadModel()
	if err != nil {
		return nil, false, err
	}
	e, err := open(ctx, folder)
	if err != nil {
		return nil, false, err
	}
	e.Model = model
	// Reading may have stopped halfway the first time, so look at what is there.
	stats, err := e.Store.Stats(ctx, 1)
	if err != nil {
		return nil, false, errors.Join(err, e.Store.Close())
	}
	return e, len(stats.Nodes) > 0, nil
}

func indexForApp(ctx context.Context, e *query.Engine) (bool, error) {
	r, err := ingest.Run(ctx, e.Store, e.Model, e.Folder, filepath.Base(e.Folder))
	return r.Written+r.Deleted+r.Vectors > 0, err
}
