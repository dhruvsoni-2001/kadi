package keys

import (
	"bytes"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
)

func mock(t *testing.T) {
	t.Helper()
	keyring.MockInit() // never touch the real password store
	if value, ok := os.LookupEnv(Variable); ok {
		os.Unsetenv(Variable)
		t.Cleanup(func() { os.Setenv(Variable, value) })
	}
}

func TestCreateAndLoad(t *testing.T) {
	mock(t)
	if _, err := Load(); !errors.Is(err, ErrNoKey) {
		t.Fatalf("before: error = %v, want ErrNoKey", err)
	}
	if err := Create(); err != nil {
		t.Fatal(err)
	}
	key, err := Load()
	if err != nil || len(key) != Size || bytes.Equal(key, make([]byte, Size)) {
		t.Fatalf("key has %d bytes, error %v", len(key), err)
	}
	if err := Create(); !errors.Is(err, ErrExists) {
		t.Errorf("second create: error = %v, want ErrExists", err)
	}
	if again, err := Load(); err != nil || !bytes.Equal(key, again) {
		t.Errorf("the key changed, error %v", err)
	}
}

func TestBackupAndRestore(t *testing.T) {
	mock(t)
	path := filepath.Join(t.TempDir(), "key.txt")
	if err := Backup(path); !errors.Is(err, ErrNoKey) {
		t.Errorf("backup without a key: error = %v, want ErrNoKey", err)
	}
	if err := Create(); err != nil {
		t.Fatal(err)
	}
	key, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := Backup(path); err != nil {
		t.Fatal(err)
	}
	if err := Backup(path); err == nil {
		t.Error("an existing file was overwritten")
	}
	if err := Restore(path); !errors.Is(err, ErrExists) {
		t.Errorf("restore over a key: error = %v, want ErrExists", err)
	}
	mock(t) // a new computer
	if err := Restore(path); err != nil {
		t.Fatal(err)
	}
	if restored, err := Load(); err != nil || !bytes.Equal(key, restored) {
		t.Errorf("the restored key differs, error %v", err)
	}
}

func TestVariableComesFirst(t *testing.T) {
	mock(t)
	if err := Create(); err != nil {
		t.Fatal(err)
	}
	want := bytes.Repeat([]byte{7}, Size)
	t.Setenv(Variable, hex.EncodeToString(want))
	if key, err := Load(); err != nil || !bytes.Equal(key, want) {
		t.Errorf("the variable was not used, error %v", err)
	}
	for _, bad := range []string{"", "1234", strings.Repeat("xy", Size)} {
		t.Setenv(Variable, bad)
		_, err := Load()
		if err == nil || bad != "" && strings.Contains(err.Error(), bad) {
			t.Errorf("%q: error = %v, want an error that does not show the value", bad, err)
		}
	}
}

func TestLockedPasswordStoreIsNotReplaced(t *testing.T) {
	mock(t)
	locked := errors.New("locked")
	keyring.MockInitWithError(locked)
	if err := Create(); !errors.Is(err, locked) {
		t.Errorf("error = %v, want %v", err, locked)
	}
}

func TestMissingPasswordStoreSaysWhatToDo(t *testing.T) {
	keyring.MockInitWithError(errors.New("no password store"))
	t.Cleanup(keyring.MockInit)
	if err := Create(); err == nil || !strings.Contains(err.Error(), Variable) {
		t.Errorf("Create() = %v, want a mention of %s", err, Variable)
	}
}
