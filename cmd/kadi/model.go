package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/dhruvsoni-2001/kadi/internal/embed"
	"github.com/dhruvsoni-2001/kadi/internal/security/netguard"
)

// download says where the model for search by meaning comes from, and how to
// know that it is the right one.
type download struct {
	address string
	hosts   []string // the only ones kadi may connect to
	files   []remoteFile
}

type remoteFile struct {
	name     string
	size     int64
	checksum string // SHA-256
}

// blink-code-16M-int8 by Minish, MIT licence, at a fixed version.
var blink = download{
	address: "https://huggingface.co/minishlab/blink-code-16M-int8/resolve/fab6ed20c9564d7c2b285cabcb977b21544bcd2c/",
	hosts:   []string{"huggingface.co:443", "us.aws.cdn.hf.co:443"},
	files: []remoteFile{
		{embed.TableFile, 16000088, "afaf3ca9c7b23fe7f15f2b815b3c506f2aa2440c0d0482a2d5c2e453c09aa625"},
		{embed.TokenizerFile, 1565224, "e045b2a8f3fefb32d2a3e3a0b50ef7c9bfa019387513d80cbb17bc4368d964d1"},
	},
}

func sha256Sum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func modelFolder() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, "kadi", "model"), nil
}

// loadModel returns nil if no model is installed.
func loadModel() (*embed.Model, error) {
	folder, err := modelFolder()
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(folder); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	m, err := embed.Load(folder)
	if err != nil {
		return nil, fmt.Errorf("%w; install it again, or delete that folder to search by words only", err)
	}
	return m, nil
}

// installModel puts a model in place once fill has written its files to a
// folder and they turn out to be usable.
func installModel(fill func(folder string) error) error {
	target, err := modelFolder()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	folder, err := os.MkdirTemp(filepath.Dir(target), "model-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(folder) // does nothing once it is renamed
	if err := fill(folder); err != nil {
		return err
	}
	if _, err := embed.Load(folder); err != nil {
		return err
	}
	if err := os.RemoveAll(target); err != nil {
		return err
	}
	return os.Rename(folder, target)
}

// addModel installs a model from a folder, for computers without internet.
func addModel(from string) error {
	return installModel(func(folder string) error {
		for _, name := range []string{embed.TableFile, embed.TokenizerFile} {
			data, err := os.ReadFile(filepath.Join(from, name))
			if err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(folder, name), data, 0o600); err != nil {
				return err
			}
		}
		return nil
	})
}

// fetchModel downloads a model and installs it.
func fetchModel(ctx context.Context, d download) error {
	client, err := netguard.NewClient(10*time.Minute, d.hosts...)
	if err != nil {
		return err
	}
	fetch := func(f remoteFile) ([]byte, error) {
		response, err := client.Get(d.address + f.name)
		if err != nil {
			return nil, err
		}
		defer response.Body.Close()
		defer context.AfterFunc(ctx, func() { response.Body.Close() })()
		if response.StatusCode != 200 {
			return nil, fmt.Errorf("the server answered %s", response.Status)
		}
		data, err := io.ReadAll(io.LimitReader(response.Body, f.size+1))
		if err := errors.Join(ctx.Err(), err); err != nil {
			return nil, err
		}
		if int64(len(data)) != f.size || sha256Sum(data) != f.checksum {
			return nil, errors.New("this is not the expected file, so it was not used")
		}
		return data, nil
	}
	return installModel(func(folder string) error {
		for _, f := range d.files {
			data, err := fetch(f)
			if errors.Is(err, netguard.ErrBlocked) {
				err = fmt.Errorf("%w; download the files yourself and run: kadi model add <folder>", err)
			}
			if err != nil {
				return fmt.Errorf("download %s: %w", f.name, err)
			}
			if err := os.WriteFile(filepath.Join(folder, f.name), data, 0o600); err != nil {
				return err
			}
		}
		return nil
	})
}
