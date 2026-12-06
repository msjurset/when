package config

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// SinceSources controls which timeline sources run for `when -since <window>`.
type SinceSources struct {
	// Default ON (high-signal)
	Brew      bool
	Git       bool
	Files     bool
	Downloads bool
	History   bool
	Apps      bool
	System    bool
	Backup    bool

	// Default OFF (opt-in / lower-signal)
	Desktop   bool
	Wake      bool
	Launchd   bool
	BrewCasks bool
	SSH       bool
	Dotfiles  bool
}

// Config holds user preferences loaded from ~/.config/when/config.toml.
type Config struct {
	Since      SinceSources
	MaxPerSrc  int
	ConfigPath string
}

// Default returns sensible defaults (high-signal sources ON, lower-signal sources OFF).
func Default() Config {
	return Config{
		Since: SinceSources{
			Brew:      true,
			Git:       true,
			Files:     true,
			Downloads: true,
			History:   true,
			Apps:      true,
			System:    true,
			Backup:    true,

			Desktop:   false,
			Wake:      false,
			Launchd:   false,
			BrewCasks: false,
			SSH:       false,
			Dotfiles:  false,
		},
		MaxPerSrc:  15,
		ConfigPath: DefaultPath(),
	}
}

// DefaultPath returns ~/.config/when/config.toml (respecting XDG_CONFIG_HOME).
func DefaultPath() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "when", "config.toml")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".config", "when", "config.toml")
	}
	return filepath.Join(home, ".config", "when", "config.toml")
}

// Load reads config from path (or DefaultPath if empty). Missing file returns Default().
func Load(path string) (Config, error) {
	cfg := Default()
	if path == "" {
		path = DefaultPath()
	}
	cfg.ConfigPath = path

	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, fmt.Errorf("opening config %s: %w", path, err)
	}
	defer f.Close()

	if err := parseTOML(f, &cfg); err != nil {
		return cfg, fmt.Errorf("parsing config %s: %w", path, err)
	}
	return cfg, nil
}

// WriteDefault writes the commented default config file.
func WriteDefault(path string, force bool) (string, error) {
	if path == "" {
		path = DefaultPath()
	}
	if !force {
		if _, err := os.Stat(path); err == nil {
			return path, fmt.Errorf("config already exists at %s (use -force to overwrite)", path)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return path, fmt.Errorf("creating config directory: %w", err)
	}
	if err := os.WriteFile(path, []byte(DefaultTOML()), 0o600); err != nil {
		return path, fmt.Errorf("writing config %s: %w", path, err)
	}
	return path, nil
}

// DefaultTOML returns the commented default configuration file contents.
func DefaultTOML() string {
	return `# Configuration for when
# Location: ~/.config/when/config.toml

# Maximum rows per source in ` + "`when -since <window>`" + `
max_per_source = 15

[since]
# High-signal sources (ON by default)
brew = true           # Homebrew formulae installed/updated (Cellar receipts)
git = true            # Git commits in CWD (or 1-level child repos if CWD is a workspace)
files = true          # Files modified in CWD
downloads = true      # Files added/modified in ~/Downloads
history = true        # Zsh command activity summary (count + top commands)
apps = true           # macOS /Applications bundles added/updated
system = true         # System boot time (if within window)
backup = true         # Latest Time Machine backup (if within window)

# Lower-signal / opt-in sources (OFF by default; can also be queried anytime via -only)
desktop = false       # Files modified on ~/Desktop
wake = false          # macOS wake events (pmset -g log)
launchd = false       # LaunchAgents/LaunchDaemons plists modified
brew_casks = false    # Homebrew Caskroom casks installed/updated
ssh = false           # Files modified in ~/.ssh
dotfiles = false      # Shell/config files modified (~/.zshrc, ~/.zsh.d, ~/.config)
`
}

// AllSourceNames lists all valid source names for `-only`.
var AllSourceNames = []string{
	"brew", "git", "files", "downloads", "history", "apps", "system", "backup",
	"desktop", "wake", "launchd", "brew_casks", "ssh", "dotfiles",
}

// ApplyOnlyFilter returns a SinceSources with ONLY the comma-separated sources enabled.
func ApplyOnlyFilter(spec string) (SinceSources, error) {
	var s SinceSources
	parts := strings.Split(spec, ",")
	matched := 0
	for _, p := range parts {
		name := strings.ToLower(strings.TrimSpace(p))
		if name == "" {
			continue
		}
		if !s.SetByName(name, true) {
			return s, fmt.Errorf("unknown source %q (valid: %s)", name, strings.Join(AllSourceNames, ", "))
		}
		matched++
	}
	if matched == 0 {
		return s, fmt.Errorf("empty -only filter")
	}
	return s, nil
}

// SetByName sets a single source toggle by its config/CLI name.
func (s *SinceSources) SetByName(name string, val bool) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "brew":
		s.Brew = val
	case "git":
		s.Git = val
	case "files", "file":
		s.Files = val
	case "downloads", "download":
		s.Downloads = val
	case "history":
		s.History = val
	case "apps", "app":
		s.Apps = val
	case "system", "boot":
		s.System = val
	case "backup":
		s.Backup = val
	case "desktop":
		s.Desktop = val
	case "wake":
		s.Wake = val
	case "launchd":
		s.Launchd = val
	case "brew_casks", "casks", "cask":
		s.BrewCasks = val
	case "ssh":
		s.SSH = val
	case "dotfiles":
		s.Dotfiles = val
	default:
		return false
	}
	return true
}

func parseTOML(f *os.File, cfg *Config) error {
	scanner := bufio.NewScanner(f)
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		line := strings.TrimSpace(stripComment(scanner.Text()))
		if line == "" || strings.HasPrefix(line, "[") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			return fmt.Errorf("line %d: expected key = value", lineNum)
		}
		key := strings.TrimSpace(line[:eq])
		val := strings.TrimSpace(line[eq+1:])

		if key == "max_per_source" {
			if n, err := strconv.Atoi(val); err == nil && n > 0 {
				cfg.MaxPerSrc = n
			}
			continue
		}
		if b, err := strconv.ParseBool(val); err == nil {
			cfg.Since.SetByName(key, b)
		}
	}
	return scanner.Err()
}

func stripComment(line string) string {
	if idx := strings.IndexByte(line, '#'); idx >= 0 {
		return line[:idx]
	}
	return line
}
