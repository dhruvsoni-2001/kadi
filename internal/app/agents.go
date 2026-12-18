package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// launch is a program to start in a terminal.
type launch struct {
	program string
	args    []string
	env     []string // added to the one of kadi
}

// agent is a program that the app can start. Each one is told about kadi for
// this start only, so the user's own settings are never changed.
type agent struct {
	id, name, about string
	program         string
	connect         func(c connection) (launch, error)
}

// connection is what an agent needs to reach kadi.
type connection struct {
	kadi   string // path of the program
	folder string
	save   func(name string, content any) (path string, err error)
}

func (c connection) args() []string { return []string{"serve", "-C", c.folder} }

// settings is the form that Claude Code and Gemini CLI share.
func (c connection) settings() any {
	return map[string]any{"mcpServers": map[string]any{"kadi": map[string]any{"command": c.kadi, "args": c.args()}}}
}

var agents = []agent{
	{"claude", "Claude Code", "Anthropic's agent, with your own account", "claude", func(c connection) (launch, error) {
		file, err := c.save("claude", c.settings())
		return launch{args: []string{"--mcp-config", file}}, err
	}},
	{"codex", "Codex", "OpenAI's agent, with your own account", "codex", func(c connection) (launch, error) {
		// TOML has no way to write ' inside '...'.
		if strings.Contains(c.kadi+c.folder, "'") {
			return launch{}, errors.New("Codex can't be connected to a folder with ' in its path")
		}
		return launch{args: []string{"-c", fmt.Sprintf("mcp_servers.kadi={command='%s',args=['%s']}", c.kadi, strings.Join(c.args(), "','"))}}, nil
	}},
	{"gemini", "Gemini CLI", "Google's agent, with your own account", "gemini", func(c connection) (launch, error) {
		file, err := c.save("gemini", c.settings())
		return launch{env: []string{"GEMINI_CLI_SYSTEM_DEFAULTS_PATH=" + file}}, err
	}},
	{"opencode", "OpenCode", "Open source, for many models", "opencode", func(c connection) (launch, error) {
		content, err := json.Marshal(map[string]any{"mcp": map[string]any{"kadi": map[string]any{
			"type": "local", "command": append([]string{c.kadi}, c.args()...), "enabled": true,
		}}})
		return launch{env: []string{"OPENCODE_CONFIG_CONTENT=" + string(content)}}, err
	}},
	{"ollama", "Ollama", "Claude Code with a model that you choose. Names ending in cloud run on Ollama's servers", "ollama", func(c connection) (launch, error) {
		file, err := c.save("claude", c.settings())
		return launch{args: []string{"launch", "claude", "--", "--mcp-config", file}}, err
	}},
	{"terminal", "Terminal", "PowerShell in this folder, for git and anything else", "powershell", func(connection) (launch, error) {
		return launch{args: []string{"-NoLogo"}}, nil
	}},
}

// find returns the path of a program. A program in the current folder doesn't
// count, because that folder may hold code that nobody checked.
func find(program string) (string, error) {
	file, err := exec.LookPath(program)
	if err != nil {
		return "", err
	}
	return filepath.Abs(file)
}

// prepare returns how to start an agent in a folder.
func (a *app) prepare(id, folder string) (agent, launch, error) {
	for _, g := range agents {
		if g.id != id {
			continue
		}
		program, err := find(g.program)
		if err != nil {
			return g, launch{}, fmt.Errorf("%s is not installed, or is not in your PATH", g.name)
		}
		l, err := g.connect(connection{a.Program, folder, func(name string, content any) (string, error) {
			return a.save(name, folder, content)
		}})
		l.program = program
		// So that "kadi" works in the terminal. Last, so it hides nothing.
		l.env = append(l.env, "PATH="+os.Getenv("PATH")+string(filepath.ListSeparator)+filepath.Dir(a.Program))
		return g, l, err
	}
	return agent{}, launch{}, errors.New("unknown agent")
}

// save writes settings for an agent to a file of the app.
func (a *app) save(name, folder string, content any) (string, error) {
	data, err := json.MarshalIndent(content, "", "  ")
	if err != nil {
		return "", err
	}
	dir := filepath.Join(a.Data, "agents")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(folder))
	file := filepath.Join(dir, name+"-"+hex.EncodeToString(sum[:4])+".json")
	return file, os.WriteFile(file, data, 0o600)
}
