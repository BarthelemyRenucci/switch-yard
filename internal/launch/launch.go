// Package launch prepares the environment and command of a new session.
//
// tmux runs a pane with the environment of its server, which comes from
// whichever shell started it first. The launch request therefore travels
// through a private file: on a command line, other users could read it.
package launch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// Request is what a pane needs to become a Claude Code session.
type Request struct {
	Dir  string   `json:"dir"`
	Argv []string `json:"argv"` // Argv[0] is an absolute path
	Env  []string `json:"env"`
}

// New builds the request that starts Claude Code in dir as an account. account
// is anything `cswap run` accepts.
func New(dir string, env []string, account string, claudeArgs []string) (Request, error) {
	if account == "" || strings.HasPrefix(account, "-") {
		return Request{}, fmt.Errorf("invalid account %q", account)
	}
	cswap, err := exec.LookPath("cswap")
	if err != nil {
		return Request{}, err
	}
	if cswap, err = filepath.Abs(cswap); err != nil {
		return Request{}, err
	}
	argv := append([]string{cswap, "run", account, "--"}, claudeArgs...)
	// claude-swap leaves them when the account is the default login. The session
	// would then use them instead of the account that was asked for.
	return Request{Dir: dir, Argv: argv, Env: WithoutCredentials(env)}, nil
}

// WithoutCredentials returns env without the variables that replace the login.
func WithoutCredentials(env []string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(credentialVars, name)
	})
}

// credentialVars take precedence over the login of Claude Code.
var credentialVars = []string{
	"ANTHROPIC_API_KEY",
	"ANTHROPIC_AUTH_TOKEN",
	"CLAUDE_CODE_API_KEY_FILE_DESCRIPTOR",
	"CLAUDE_CODE_OAUTH_TOKEN",
	"CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR",
}

// Save writes the request to a file only the user can read. Exec removes it.
func (r Request) Save() (path string, err error) {
	data, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp(os.Getenv("XDG_RUNTIME_DIR"), "switch-yard-*.json")
	if err != nil {
		return "", fmt.Errorf("save launch request: %w", err)
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", fmt.Errorf("save launch request: %w", err)
	}
	return f.Name(), nil
}

// Exec replaces the current process with the saved request, so that the pane,
// cswap and Claude Code share one PID. It returns only on failure.
func Exec(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read launch request: %w", err)
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove launch request: %w", err)
	}
	var r Request
	if err := json.Unmarshal(data, &r); err != nil || len(r.Argv) == 0 {
		return fmt.Errorf("invalid launch request %s: %v", path, err)
	}
	if err := os.Chdir(r.Dir); err != nil {
		return err
	}
	return fmt.Errorf("%s: %w", r.Argv[0], syscall.Exec(r.Argv[0], r.Argv, r.paneEnv(os.Environ())))
}

// paneEnv is the requested environment, except for what describes the terminal.
func (r Request) paneEnv(pane []string) []string {
	env := slices.DeleteFunc(slices.Clone(r.Env), func(kv string) bool {
		return describesTerminal(kv) || strings.HasPrefix(kv, "PWD=")
	})
	for _, kv := range pane {
		if describesTerminal(kv) {
			env = append(env, kv)
		}
	}
	return append(env, "PWD="+r.Dir)
}

func describesTerminal(kv string) bool {
	name, _, _ := strings.Cut(kv, "=")
	switch name {
	case "TERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION", "TMUX", "TMUX_PANE":
		return true
	}
	return false
}

// sessionVars are set by Claude Code for the programs it runs. A new session
// that inherited them would believe it is a child of the first one, or use its
// account. Other CLAUDE_* variables are settings of the user.
var sessionVars = []string{
	"AI_AGENT",
	"CLAUDECODE",
	"CLAUDE_CODE_CHILD_NOTES_DIR",
	"CLAUDE_CODE_CHILD_SESSION",
	"CLAUDE_CODE_ENTRYPOINT",
	"CLAUDE_CODE_EXECPATH",
	"CLAUDE_CODE_MESSAGING_SOCKET",
	"CLAUDE_CODE_MESSAGING_TOKEN",
	"CLAUDE_CODE_PERSONS_COREDUMP_FILTER",
	"CLAUDE_CODE_SESSION_ATTENDED",
	"CLAUDE_CODE_SESSION_ID",
	"CLAUDE_CODE_STARTER_READS_FOLDER_SETTINGS",
	"CLAUDE_CONFIG_DIR",
	"CLAUDE_EFFORT",
	"CLAUDE_PID",
	"CLAUDE_SECURESTORAGE_CONFIG_DIR",
	"SY_BIN",
	"TMUX",
	"TMUX_PANE",
}

// CleanEnv removes what ties an environment to the session it comes from.
func CleanEnv(env []string) []string {
	insideClaude := slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "CLAUDECODE=") })
	return slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		// Claude Code disables the editor of the commands it runs.
		return slices.Contains(sessionVars, name) || insideClaude && name == "GIT_EDITOR"
	})
}

// FromProcess returns the directory and the clean environment of a running
// session, to open another one beside it.
func FromProcess(procRoot string, pid int) (dir string, env []string, err error) {
	proc := filepath.Join(procRoot, strconv.Itoa(pid))
	dir, err = os.Readlink(filepath.Join(proc, "cwd"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil, errors.New("this session has ended")
	}
	if err != nil {
		return "", nil, fmt.Errorf("read session directory: %w", err)
	}
	data, err := os.ReadFile(filepath.Join(proc, "environ"))
	if err != nil {
		return "", nil, fmt.Errorf("read session environment: %w", err)
	}
	// Empty while the process is being replaced, or for a zombie. Without PATH and
	// HOME, the new session could not work.
	if len(data) == 0 {
		return "", nil, errors.New("the environment of this session is not readable; try again")
	}
	for kv := range bytes.SplitSeq(bytes.TrimRight(data, "\x00"), []byte{0}) {
		env = append(env, string(kv))
	}
	return dir, CleanEnv(env), nil
}
