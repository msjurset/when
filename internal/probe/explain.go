package probe

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/msjurset/when/internal/config"
)

// ExplainStep describes a single probe or data source that `when` will consult.
type ExplainStep struct {
	Tag    string `json:"tag"`
	Source string `json:"source"`
	Detail string `json:"detail"`
}

// ExplainPlan is the deterministic query plan returned by `when -explain`.
type ExplainPlan struct {
	Target   string        `json:"target"`
	Route    string        `json:"route"`
	Summary  string        `json:"summary"`
	Steps    []ExplainStep `json:"steps,omitempty"`
	Disabled []string      `json:"disabled,omitempty"`
}

// Explain returns the exact routing plan for a target without executing external probes.
func Explain(target string, opts Options) ExplainPlan {
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	cwd := opts.CWD
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	histFile := opts.HistoryFile
	if histFile == "" {
		histFile = defaultHistoryFile()
	}
	cellarDirs := opts.CellarDirs
	if len(cellarDirs) == 0 {
		cellarDirs = defaultCellarDirs()
	}

	// 1. Cron expression calculator
	if _, ok := ParseCron(target); ok {
		trimmed := strings.TrimSpace(target)
		extra := trimmed
		if expanded, ok := cronPresets[strings.ToLower(trimmed)]; ok {
			extra = fmt.Sprintf("%s -> %s", trimmed, expanded)
		}
		return ExplainPlan{
			Target:  target,
			Route:   "Cron Schedule Calculator",
			Summary: "Pure local calculation of the next 5 trigger times for a cron expression (does not read crontab).",
			Steps: []ExplainStep{
				{Tag: "cron", Source: "5-field cron parser", Detail: fmt.Sprintf("Evaluates %s forward from current local time (tip: use `when cron` to list real crontab jobs).", extra)},
			},
		}
	}

	// 2. Date math
	if entries := probeDateMath(now, target); len(entries) > 0 {
		return ExplainPlan{
			Target:  target,
			Route:   "Relative Date Arithmetic",
			Summary: "Computes a date/time offset relative to now in local time and UTC.",
			Steps: []ExplainStep{
				{Tag: "date", Source: "time.Now() offset", Detail: fmt.Sprintf("Applies offset %q (+/-/d/w/mo/y/h/m/s) and prints local date, weekday, UTC RFC3339, and Unix epoch.", target)},
			},
		}
	}

	// 3. Epoch / ISO timestamp
	if entries := probeTimestamp(now, target); len(entries) > 0 {
		return ExplainPlan{
			Target:  target,
			Route:   "Timestamp / Epoch Converter",
			Summary: "Parses a Unix epoch (seconds or milliseconds) or ISO-8601/RFC3339 timestamp into local time, UTC, and relative age.",
			Steps: []ExplainStep{
				{Tag: "time", Source: "timestamp parser", Detail: "Detects 9-10 digit seconds, 13 digit milliseconds, RFC3339, RFC1123, or YYYY-MM-DD [HH:MM[:SS]]."},
			},
		}
	}

	// 4. Timezone / world clock
	if entries := probeTimezone(now, target); len(entries) > 0 {
		return ExplainPlan{
			Target:  target,
			Route:   "World Clock / Timezone Lookup",
			Summary: "Converts current time into the requested city alias or IANA timezone and computes the hour delta vs local time.",
			Steps: []ExplainStep{
				{Tag: "tz", Source: "IANA tzdata", Detail: fmt.Sprintf("Resolves %q -> %s via time.LoadLocation.", target, entries[0].Label)},
			},
		}
	}

	// 5. System & schedule keywords
	lower := strings.ToLower(strings.TrimSpace(target))
	switch lower {
	case "boot", "uptime":
		return ExplainPlan{
			Target:  target,
			Route:   "System Boot Probe (keyword)",
			Summary: "Reads the kernel boot timestamp, OS version/build, architecture, and current 1/5/15-minute load averages.",
			Steps: []ExplainStep{
				{Tag: "system", Source: "sysctl -n kern.boottime", Detail: "Extracts boot Unix epoch on macOS (falls back to `uptime` on other platforms)."},
				{Tag: "system", Source: "sw_vers + sysctl -n vm.loadavg", Detail: "Adds macOS version, build number, architecture, and load averages to DETAILS."},
			},
		}
	case "sleep":
		return ExplainPlan{
			Target:  target,
			Route:   "System Sleep Probe (keyword)",
			Summary: "Shows the 5 most recent macOS sleep transitions with reason, power/battery level, and sleep duration.",
			Steps: []ExplainStep{
				{Tag: "system", Source: "pmset -g log", Detail: "Scans from newest to oldest for lines containing \"Entering Sleep\"."},
				{Tag: "system", Source: "pmset parser", Detail: "Extracts sleep reason ('Clamshell Sleep', 'Maintenance Sleep', 'Idle Sleep'), AC/Battery %, and duration in seconds."},
			},
		}
	case "wake":
		return ExplainPlan{
			Target:  target,
			Route:   "System Wake Probe (keyword)",
			Summary: "Shows the 5 most recent full macOS wake events (filtering out background DarkWake-only and Wake Request noise).",
			Steps: []ExplainStep{
				{Tag: "system", Source: "pmset -g log", Detail: "Scans from newest to oldest for full wake lines (\"Wake from\" or \"FullWake\")."},
				{Tag: "system", Source: "pmset parser", Detail: "Extracts wake type, human trigger (lid / HID Activity / UserActivity Assertion), and AC/Battery %."},
			},
		}
	case "backup", "timemachine":
		return ExplainPlan{
			Target:  target,
			Route:   "Time Machine Backup Probe (keyword)",
			Summary: "Checks the latest completed macOS Time Machine snapshot timestamp.",
			Steps: []ExplainStep{
				{Tag: "backup", Source: "tmutil latestbackup", Detail: "Parses the YYYY-MM-DD-HHMMSS snapshot name into local time and relative age."},
			},
		}
	case "cron", "jobs", "crontab":
		return ExplainPlan{
			Target:  target,
			Route:   "Live Crontab Jobs Probe (keyword)",
			Summary: "Lists every active job in your user crontab sorted chronologically by next fire time.",
			Steps: []ExplainStep{
				{Tag: "cron", Source: "crontab -l", Detail: "Ignores comments and env assignments, parses each 5-field schedule or @preset, computes next run, and displays the full job command."},
			},
		}
	}

	// 6. Web / Domain / TLS URL
	if strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "tls://") || looksLikeDomain(target, cwd) {
		isTLSOnly := strings.HasPrefix(lower, "tls://")
		isHTTPOrHTTPS := strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
		steps := []ExplainStep{
			{Tag: "domain", Source: "https://rdap.org/domain/<root>", Detail: "Queries RFC 7483 RDAP JSON for domain registration, last-updated, and expiration dates (3s timeout)."},
			{Tag: "cert", Source: "TLS handshake (<host>:443)", Detail: "Connects via Go crypto/tls to read leaf X.509 NotBefore (issued), NotAfter (expires), CN, and Issuer (2s timeout)."},
		}
		if !isTLSOnly && isHTTPOrHTTPS {
			steps = append(steps, ExplainStep{
				Tag:    "http",
				Source: "HTTP HEAD " + target,
				Detail: "Checks server Last-Modified and Expires response headers (2.5s timeout).",
			})
		}
		return ExplainPlan{
			Target:  target,
			Route:   "Web, Domain & TLS Probe (concurrent)",
			Summary: "Concurrently inspects domain lifecycle (RDAP), TLS certificate validity, and HTTP timestamp headers.",
			Steps:   steps,
		}
	}

	// 7. Port or PID
	if strings.HasPrefix(target, ":") && isAllDigits(target[1:]) {
		return ExplainPlan{
			Target:  target,
			Route:   "Listening Port Probe",
			Summary: "Finds the process bound to the given port and reports when that process started.",
			Steps: []ExplainStep{
				{Tag: "proc", Source: "lsof -nP -i " + target + " -sTCP:LISTEN", Detail: "Resolves listening PID(s) (falls back to all sockets on that port if no TCP LISTEN)."},
				{Tag: "proc", Source: "ps -p <pid> -o lstart=,comm=", Detail: "Parses exact process start time and executable path."},
			},
		}
	}
	if strings.HasPrefix(lower, "pid:") && isAllDigits(target[4:]) {
		return ExplainPlan{
			Target:  target,
			Route:   "Process PID Probe",
			Summary: "Looks up the start timestamp and executable name for a specific PID.",
			Steps: []ExplainStep{
				{Tag: "proc", Source: "ps -p " + target[4:] + " -o lstart=,comm=", Detail: "Parses exact process start time and command path."},
			},
		}
	}

	// 8. General concurrent multi-probe fan-out
	cellarRoot := "/opt/homebrew/Cellar"
	if len(cellarDirs) > 0 {
		cellarRoot = cellarDirs[0]
	}
	steps := []ExplainStep{
		{Tag: "file", Source: "os.Stat + git log -1", Detail: fmt.Sprintf("Checks %s (relative to CWD) for mtime, macOS birthtime, X.509 cert expiry (.pem/.crt), and last git commit.", target)},
		{Tag: "git", Source: "git rev-parse + git log -1", Detail: fmt.Sprintf("Checks whether %q is a git branch, tag, or commit SHA in %s.", target, cwd)},
		{Tag: "brew", Source: filepath.Join(cellarRoot, target, "*", "INSTALL_RECEIPT.json"), Detail: "Reads Homebrew install/update epoch directly from the Cellar receipt (zero `brew` subprocess)."},
		{Tag: "history", Source: histFile, Detail: "Scans Zsh EXTENDED_HISTORY timestamps for first run, last run, and total run count."},
		{Tag: "cron", Source: "crontab -l", Detail: fmt.Sprintf("Matches active crontab commands containing %q and computes their next fire time.", target)},
	}
	if !strings.ContainsAny(target, "/ \t") {
		steps = append(steps, ExplainStep{
			Tag:    "proc",
			Source: "pgrep -x " + target + " + ps",
			Detail: "Checks running processes matching the exact name and reports their start times.",
		})
	}
	if runtime.GOOS == "darwin" && !strings.ContainsAny(target, " \t") {
		steps = append(steps,
			ExplainStep{
				Tag:    "launchd",
				Source: "~/Library/LaunchAgents + /Library/Launch*",
				Detail: fmt.Sprintf("Scans matching *%s*.plist files for StartInterval, StartCalendarInterval, or KeepAlive.", target),
			},
			ExplainStep{
				Tag:    "app",
				Source: "mdls /Applications/" + target + ".app",
				Detail: "Reads Spotlight kMDItemLastUsedDate and kMDItemDateAdded metadata.",
			},
		)
	}

	return ExplainPlan{
		Target:  target,
		Route:   "Multi-Probe Concurrent Fan-Out",
		Summary: fmt.Sprintf("Runs %d local probes concurrently for %q and displays all matching timestamps.", len(steps), target),
		Steps:   steps,
	}
}

// ExplainSince returns the active and disabled sources for `when -explain -since <window>`.
func ExplainSince(sinceSpec string, cfgPath string, sources config.SinceSources, maxPer int, onlyOverride string) (ExplainPlan, error) {
	now := time.Now()
	cutoff, err := ParseSince(now, sinceSpec)
	if err != nil {
		return ExplainPlan{}, err
	}

	type srcDef struct {
		name    string
		enabled bool
		source  string
		detail  string
	}
	defs := []srcDef{
		{"brew", sources.Brew, "Cellar/*/INSTALL_RECEIPT.json", "Homebrew formulae installed/updated since cutoff"},
		{"git", sources.Git, "git log --since", "Commits in CWD, or 1-level child .git repos if CWD is a workspace"},
		{"files", sources.Files, "os.ReadDir(CWD)", "Files/directories modified in CWD since cutoff"},
		{"downloads", sources.Downloads, "~/Downloads", "Files added/modified in ~/Downloads since cutoff"},
		{"history", sources.History, "~/.zsh_history", "Summary of Zsh commands run since cutoff (total count + top 4 commands)"},
		{"apps", sources.Apps, "/Applications/*.app", "macOS app bundles installed/updated since cutoff"},
		{"system", sources.System, "sysctl -n kern.boottime", "System boot event if within cutoff window"},
		{"backup", sources.Backup, "tmutil latestbackup", "Latest Time Machine backup if within cutoff window"},
		{"desktop", sources.Desktop, "~/Desktop", "Files modified on ~/Desktop since cutoff"},
		{"wake", sources.Wake, "pmset -g log", "Full macOS wake events since cutoff"},
		{"sleep", sources.Sleep, "pmset -g log", "macOS sleep transitions since cutoff"},
		{"launchd", sources.Launchd, "LaunchAgents / LaunchDaemons", "Plist files modified since cutoff"},
		{"brew_casks", sources.BrewCasks, "Caskroom/*", "Homebrew casks installed/updated since cutoff"},
		{"ssh", sources.SSH, "~/.ssh", "Files modified in ~/.ssh since cutoff"},
		{"dotfiles", sources.Dotfiles, "~/.zshrc, ~/.zsh.d, ~/.config", "Shell and config files modified since cutoff"},
		{"crashes", sources.Crashes, "DiagnosticReports/*.{ips,crash}", "macOS crash reports written since cutoff"},
		{"mac_updates", sources.MacUpdates, "/Library/Receipts/InstallHistory.plist", "macOS, App Store, and .pkg installs since cutoff"},
		{"screenshots", sources.Screenshots, "screencapture dir / ~/Desktop", "Screenshots and screen recordings captured since cutoff"},
		{"trash", sources.Trash, "~/.Trash", "Files moved to Trash since cutoff"},
		{"documents", sources.Documents, "~/Documents", "Files modified in ~/Documents since cutoff"},
		{"local_bin", sources.LocalBin, "~/.local/bin, ~/bin, $GOBIN", "Custom binaries/scripts updated since cutoff"},
		{"python_tools", sources.PythonTools, "uv/tools & pipx/venvs", "Python CLI tools installed/upgraded since cutoff"},
		{"cargo_bins", sources.CargoBins, "~/.cargo/bin", "Rust binaries installed/updated since cutoff"},
		{"node_globals", sources.NodeGlobals, "lib/node_modules", "Global npm packages updated since cutoff"},
	}

	var steps []ExplainStep
	var disabled []string
	for _, d := range defs {
		if d.enabled {
			steps = append(steps, ExplainStep{Tag: d.name, Source: d.source, Detail: d.detail})
		} else {
			disabled = append(disabled, d.name)
		}
	}

	summary := fmt.Sprintf("Cutoff: %s (%s) · max %d rows/source · config: %s",
		cutoff.Format("2006-01-02 15:04:05 MST"), FormatRelative(now, cutoff), maxPer, cfgPath)
	if onlyOverride != "" {
		summary += fmt.Sprintf(" (overridden by -only %s)", onlyOverride)
	}

	return ExplainPlan{
		Target:   "since " + sinceSpec,
		Route:    "Timeline Window Probe (-since)",
		Summary:  summary,
		Steps:    steps,
		Disabled: disabled,
	}, nil
}
