package config

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	DownloadDir    string           `yaml:"download_dir"`
	Concurrency    int              `yaml:"concurrency"`
	MaxConnections int              `yaml:"max_connections"`
	RequestDelay   time.Duration    `yaml:"request_delay"`
	NoResume       bool             `yaml:"no_resume"`
	Layout         LayoutConfig     `yaml:"layout"`
	Records        bool             `yaml:"records"`
	Library        LibraryConfig    `yaml:"library"`
	State          string           `yaml:"state"`
	Cookies        []string         `yaml:"cookies"`
	Logins         map[string]Login `yaml:"logins"`
	Sites          SitesConfig      `yaml:"sites"`
	MCP            MCPConfig        `yaml:"mcp"`

	// Notices are deprecation warnings for the CLI to print.
	Notices []string `yaml:"-"`
}

// MCPConfig is what an AI app may do beyond looking and downloading.
type MCPConfig struct {
	Allow Names `yaml:"allow"`
}

// MCPAllowFollow lets it change the follow list.
const MCPAllowFollow = "follow"

// MCPAllowGroups is every value mcp.allow takes.
var MCPAllowGroups = []string{MCPAllowFollow}

func (m MCPConfig) Allows(group string) bool { return slices.Contains(m.Allow, group) }

// Check refuses a name that is no group, so that a typo is noticed.
func (m MCPConfig) Check() error {
	for _, g := range m.Allow {
		if !slices.Contains(MCPAllowGroups, g) {
			return fmt.Errorf("mcp.allow: unknown group %q (valid: %s)", g, strings.Join(MCPAllowGroups, ", "))
		}
	}
	return nil
}

// Names is a list in the config that may be written as one word.
type Names []string

func (n *Names) UnmarshalYAML(v *yaml.Node) error {
	if v.Kind == yaml.ScalarNode {
		var one string
		if err := v.Decode(&one); err != nil {
			return err
		}
		if *n = nil; one != "" {
			*n = Names{one}
		}
		return nil
	}
	var list []string
	if err := v.Decode(&list); err != nil {
		return err
	}
	*n = list
	return nil
}

// LibraryConfig says where --missing looks. Secrets are named by environment
// variable, never stored in the file.
type LibraryConfig struct {
	Source  Names                   `yaml:"source"`
	Stash   StashConfig             `yaml:"stash"`
	Cove    CoveConfig              `yaml:"cove"`
	Servers map[string]ServerConfig `yaml:"servers"`
}

// ServerConfig is one more Stash or Cove, for people who have several.
type ServerConfig struct {
	Type        string `yaml:"type"`
	URL         string `yaml:"url"`
	APIKeyEnv   string `yaml:"api_key_env"`
	Username    string `yaml:"username"`
	PasswordEnv string `yaml:"password_env"`
	APITokenEnv string `yaml:"api_token_env"`
}

// Server is a configured Stash or Cove with its name.
type Server struct {
	Name string
	ServerConfig
}

// The names of the two servers with a place of their own, which are also the
// types, and the name for every server.
const (
	LibraryStash = "stash"
	LibraryCove  = "cove"
	LibraryAll   = "all"
)

// All is every configured server: stash, cove, then the others by name.
func (l LibraryConfig) All() []Server {
	var out []Server
	for _, name := range append([]string{LibraryStash, LibraryCove}, slices.Sorted(maps.Keys(l.Servers))...) {
		if s, ok := l.Server(name); ok && s.URL != "" {
			out = append(out, s)
		}
	}
	return out
}

// Server finds a server by name. It knows stash and cove even without a URL.
func (l LibraryConfig) Server(name string) (Server, bool) {
	switch name {
	case LibraryStash:
		return Server{name, ServerConfig{Type: name, URL: l.Stash.URL, APIKeyEnv: l.Stash.APIKeyEnv}}, true
	case LibraryCove:
		return Server{name, ServerConfig{Type: name, URL: l.Cove.URL, Username: l.Cove.Username, PasswordEnv: l.Cove.PasswordEnv, APITokenEnv: l.Cove.APITokenEnv}}, true
	}
	s, ok := l.Servers[name]
	return Server{name, s}, ok
}

// Check refuses a server that --missing could not name or read.
func (l LibraryConfig) Check() error {
	for _, name := range slices.Sorted(maps.Keys(l.Servers)) {
		s, key := l.Servers[name], "library.servers."+name
		switch {
		case name == "" || name != strings.TrimSpace(name) || strings.ContainsAny(name, `,/\`):
			return fmt.Errorf("library.servers: %q cannot be a name: no commas, slashes or spaces around it", name)
		case slices.Contains([]string{LibraryStash, LibraryCove, LibraryAll, "config"}, name):
			return fmt.Errorf("%s: this name has a meaning of its own; choose another", key)
		case s.Type != LibraryStash && s.Type != LibraryCove:
			return fmt.Errorf("%s.type must be stash or cove, not %q", key, s.Type)
		case s.URL == "":
			return fmt.Errorf("%s.url is not set", key)
		case s.Type == LibraryStash && (s.Username != "" || s.PasswordEnv != "" || s.APITokenEnv != ""):
			return fmt.Errorf("%s: a Stash takes only api_key_env", key)
		case s.Type == LibraryCove && s.APIKeyEnv != "":
			return fmt.Errorf("%s: a Cove takes username with password_env, or api_token_env, not api_key_env", key)
		}
	}
	return nil
}

type StashConfig struct {
	URL       string `yaml:"url"`
	APIKeyEnv string `yaml:"api_key_env"`
}

type CoveConfig struct {
	URL         string `yaml:"url"`
	Username    string `yaml:"username"`
	PasswordEnv string `yaml:"password_env"`
	APITokenEnv string `yaml:"api_token_env"`
}

type LayoutConfig struct {
	Host    string `yaml:"host"`
	Creator string `yaml:"creator"`
	Studio  string `yaml:"studio"`
}

// Login is a site membership: username and password in the config, or the
// password in an environment variable, or both in a file (username on line 1,
// password on line 2).
type Login struct {
	Username        string `yaml:"username"`
	Password        string `yaml:"password"`
	PasswordEnv     string `yaml:"password_env"`
	CredentialsFile string `yaml:"credentials_file"`
}

// Resolve returns the username and password, or empty strings.
func (l Login) Resolve() (string, string, error) {
	if l.CredentialsFile != "" {
		data, err := os.ReadFile(ExpandPath(l.CredentialsFile))
		if err != nil {
			return "", "", err
		}
		lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
		if len(lines) < 2 || strings.TrimSpace(lines[0]) == "" {
			return "", "", fmt.Errorf("%s: want the username on line 1 and the password on line 2", l.CredentialsFile)
		}
		return strings.TrimSpace(lines[0]), strings.TrimRight(lines[1], "\r"), nil
	}
	if l.Username == "" {
		return "", "", nil
	}
	if l.Password != "" {
		return l.Username, l.Password, nil
	}
	if l.PasswordEnv != "" {
		return l.Username, os.Getenv(l.PasswordEnv), nil
	}
	return l.Username, "", nil
}

type SitesConfig struct {
	Gofile GofileConfig `yaml:"gofile"`
}

type GofileConfig struct {
	AccountToken string `yaml:"account_token"`
}

func defaults() Config {
	return Config{
		DownloadDir: defaultDownloadDir(),
		Records:     true,
	}
}

func Load() (*Config, error) {
	cfg := defaults()

	if err := readFile(&cfg); err != nil {
		return nil, err
	}
	applyEnv(&cfg)
	cfg.DownloadDir = ExpandPath(cfg.DownloadDir)
	return &cfg, nil
}

// Example is the commented starter config that spolia config init writes.
//
//go:embed example.yaml
var Example []byte

// Path is where Spolia reads its config file.
func Path() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "spolia", "config.yaml"), nil
}

func readFile(cfg *Config) error {
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil
	}
	path := filepath.Join(dir, "spolia", "config.yaml")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		old := filepath.Join(dir, "msd", "config.yaml")
		if data, err = os.ReadFile(old); err == nil {
			cfg.Notices = append(cfg.Notices, fmt.Sprintf("read the old msd config %s; move it to %s", old, path))
		}
	}
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			cfg.Notices = append(cfg.Notices, fmt.Sprintf("the config cannot be read, so defaults are used: %v", err))
		}
		return nil
	}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func applyEnv(cfg *Config) {
	if v := cfg.env("DOWNLOAD_DIR"); v != "" {
		cfg.DownloadDir = v
	}
	if v := cfg.env("CONCURRENCY"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.Concurrency = n
		}
	}
	if v := cfg.env("GOFILE_TOKEN"); v != "" {
		cfg.Sites.Gofile.AccountToken = v
	} else if v := os.Getenv("GOFILE_TOKEN"); v != "" {
		cfg.Sites.Gofile.AccountToken = v
	}
}

// env reads SPOLIA_<name>, falling back to the pre-rename MSD_<name>.
func (cfg *Config) env(name string) string {
	if v := os.Getenv("SPOLIA_" + name); v != "" {
		return v
	}
	if v := os.Getenv("MSD_" + name); v != "" {
		cfg.Notices = append(cfg.Notices, fmt.Sprintf("MSD_%s is deprecated; use SPOLIA_%s", name, name))
		return v
	}
	return ""
}

// DefaultStatePath is where the state lives unless the config says otherwise:
// $XDG_DATA_HOME/spolia on Linux (~/.local/share), the user's application
// data folder elsewhere.
func DefaultStatePath() string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "spolia", "state.db")
	}
	switch runtime.GOOS {
	case "linux", "freebsd", "openbsd", "netbsd":
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, ".local", "share", "spolia", "state.db")
		}
	case "windows":
		if d := os.Getenv("LocalAppData"); d != "" {
			return filepath.Join(d, "spolia", "state.db")
		}
	}
	if d, err := os.UserConfigDir(); err == nil {
		return filepath.Join(d, "spolia", "state.db")
	}
	return "spolia-state.db"
}

func defaultDownloadDir() string {
	if dir := xdgUserDir("XDG_DOWNLOAD_DIR"); dir != "" {
		return dir
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "Downloads")
	}
	return "."
}

func xdgUserDir(key string) string {
	configHome := os.Getenv("XDG_CONFIG_HOME")
	if configHome == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return ""
		}
		configHome = filepath.Join(home, ".config")
	}

	data, err := os.ReadFile(filepath.Join(configHome, "user-dirs.dirs"))
	if err != nil {
		return ""
	}

	prefix := key + "="
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		value := strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, prefix)), `"`)
		return ExpandPath(value)
	}
	return ""
}

func ExpandPath(path string) string {
	if path == "" {
		return path
	}

	if path == "~" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return home
		}
	}
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return filepath.Join(home, strings.TrimPrefix(path, "~/"))
		}
	}

	expanded := os.Expand(path, func(name string) string {
		if name == "XDG_DOWNLOAD_DIR" {
			return defaultDownloadDir()
		}
		return os.Getenv(name)
	})

	// os.Expand is plain string substitution, so a config value written the
	// natural way — "$HOME/downloads" — comes back as `C:\Users\x/downloads`
	// on Windows. Clean normalises the separator (and is a no-op elsewhere
	// beyond tidying the path, which the ~ branches above already do via Join).
	return filepath.Clean(expanded)
}
