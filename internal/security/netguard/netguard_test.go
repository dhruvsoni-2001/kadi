package netguard

import (
	"errors"
	"go/parser"
	"go/token"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func client(t *testing.T, allowed ...string) *http.Client {
	t.Helper()
	c, err := NewClient(5*time.Second, allowed...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.CloseIdleConnections)
	return c
}

func TestLocalServersAreReachable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer server.Close()
	for _, url := range []string{server.URL, strings.Replace(server.URL, "127.0.0.1", "localhost", 1)} {
		resp, err := client(t).Get(url)
		if err != nil {
			t.Errorf("%s: %v", url, err)
			continue
		}
		resp.Body.Close()
	}
}

func TestOutsideAddressesAreBlocked(t *testing.T) {
	// 192.0.2.0/24 and .invalid are reserved, so nothing is contacted even if
	// the guard fails.
	for _, url := range []string{
		"http://192.0.2.1/", "https://192.0.2.1/", "http://[2001:db8::1]/",
		"http://kadi.invalid/", "http://localhost.kadi.invalid/", "http://127.0.0.1.kadi.invalid/",
	} {
		resp, err := client(t, "other.invalid:443").Get(url)
		if err == nil {
			resp.Body.Close()
		}
		if !errors.Is(err, ErrBlocked) {
			t.Errorf("%s: error = %v, want ErrBlocked", url, err)
		}
	}
}

func TestRedirectsAndProxiesCannotEscape(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://192.0.2.1:8080")
	server := httptest.NewServer(http.RedirectHandler("http://kadi.invalid/", http.StatusFound))
	defer server.Close()
	resp, err := client(t).Get(server.URL)
	if err == nil {
		resp.Body.Close()
	}
	if !errors.Is(err, ErrBlocked) {
		t.Errorf("error = %v, want ErrBlocked", err)
	}
}

func TestAllowedAddress(t *testing.T) {
	// The name does not exist. Reaching the name lookup shows it was let through.
	c := client(t, "API.kadi.invalid:80")
	if _, err := c.Get("http://api.kadi.invalid/"); err == nil || errors.Is(err, ErrBlocked) {
		t.Errorf("allowed address: error = %v, want a lookup error", err)
	}
	if _, err := c.Get("http://api.kadi.invalid:81/"); !errors.Is(err, ErrBlocked) {
		t.Errorf("other port: error = %v, want ErrBlocked", err)
	}
	for _, bad := range []string{"example.com", ":443", "example.com:", ""} {
		if _, err := NewClient(time.Second, bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

// TestOnlyNetguardUsesTheNetwork keeps the guard from being bypassed by accident.
// Add a package here only after checking that it can't connect to the outside.
func TestOnlyNetguardUsesTheNetwork(t *testing.T) {
	allowed := []string{"internal/security/netguard", "internal/web", "internal/app"}
	root := filepath.Join("..", "..", "..")
	checked := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() != ".." && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		checked++
		rel, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil || slices.Contains(allowed, filepath.ToSlash(rel)) {
			return err
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, i := range file.Imports {
			if name := strings.Trim(i.Path.Value, `"`); name == "net" || name == "net/http" || name == "crypto/tls" {
				t.Errorf("%s imports %s; use netguard", path, name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// The web view and the app only answer their own page. They must not make
	// requests.
	var views []string
	for _, name := range []string{"web", "app"} {
		found, err := filepath.Glob(filepath.Join(root, "internal", name, "*.go"))
		if err != nil || len(found) == 0 {
			t.Fatalf("no files in internal/%s, error %v", name, err)
		}
		views = append(views, found...)
	}
	for _, name := range views {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, call := range []string{"http.Client", "http.Default", "http.Get", "http.Head(", "http.Post", "http.NewRequest", "http.Transport", "net.Dial", "Dialer"} {
			if strings.Contains(string(source), call) {
				t.Errorf("%s uses %s; use netguard", name, call)
			}
		}
	}
	if checked < 10 {
		t.Errorf("checked only %d files; is the root folder right?", checked)
	}
}
