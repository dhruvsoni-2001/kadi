// Package keys keeps the key that encrypts kadi's databases. The key is in the
// operating system's password store: Credential Manager on Windows, Keychain on
// macOS and Secret Service on Linux.
package keys

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/zalando/go-keyring"
)

// Size is the length of a key in bytes.
const Size = 32

// Variable is an environment variable that holds the key as hex. It is meant for
// servers without a password store, and is used before the stored key.
const Variable = "KADI_KEY"

const account = "database-key"

// service is a variable so that a test can use another entry.
var service = "kadi"

// Errors that callers can test for.
var (
	ErrNoKey  = errors.New("no key found")
	ErrExists = errors.New("a key already exists")
)

// Load returns the key, or ErrNoKey if there is none.
func Load() ([]byte, error) {
	if value, ok := os.LookupEnv(Variable); ok {
		key, err := parse(value)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", Variable, err)
		}
		return key, nil
	}
	return stored()
}

func stored() ([]byte, error) {
	value, err := keyring.Get(service, account)
	if errors.Is(err, keyring.ErrNotFound) {
		return nil, ErrNoKey
	}
	if err != nil {
		return nil, fmt.Errorf("read the key from the password store (if there is none, set %s instead): %w", Variable, err)
	}
	key, err := parse(value)
	if err != nil {
		return nil, fmt.Errorf("read the key from the password store: %w", err)
	}
	return key, nil
}

// Create makes a new random key and stores it. It returns ErrExists if there is
// one already, because replacing it would lock every existing database.
func Create() error {
	key := make([]byte, Size)
	if _, err := rand.Read(key); err != nil {
		return fmt.Errorf("create key: %w", err)
	}
	return save(key)
}

func save(key []byte) error {
	if _, err := stored(); err == nil {
		return ErrExists
	} else if !errors.Is(err, ErrNoKey) {
		return err
	}
	if err := keyring.Set(service, account, hex.EncodeToString(key)); err != nil {
		return fmt.Errorf("save the key in the password store: %w", err)
	}
	return nil
}

// Backup writes the key to a new file. Anyone who can read the file can open the
// databases. On Windows, the folder decides who can read it; elsewhere, only the
// current user can.
func Backup(path string) error {
	key, err := Load()
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("back up key: %w", err)
	}
	_, err = f.WriteString(hex.EncodeToString(key) + "\n")
	if err := errors.Join(err, f.Close()); err != nil {
		return errors.Join(fmt.Errorf("back up key: %w", err), os.Remove(path))
	}
	return nil
}

// Restore stores the key from a file written by Backup. It returns ErrExists if
// there is a key already.
func Restore(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("restore key: %w", err)
	}
	key, err := parse(string(data))
	if err != nil {
		return fmt.Errorf("restore key: %w", err)
	}
	return save(key)
}

// parse never includes the value in an error, because it may be a real key with
// a typing mistake.
func parse(value string) ([]byte, error) {
	key, err := hex.DecodeString(strings.TrimSpace(value))
	if err != nil || len(key) != Size {
		return nil, fmt.Errorf("not a key: want %d hex characters", 2*Size)
	}
	return key, nil
}
