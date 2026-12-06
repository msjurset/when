package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/msjurset/when/internal/config"
	"github.com/msjurset/when/internal/probe"
)

var version = "0.7.1"

var reNegDateOffset = regexp.MustCompile(`^-\d+(mo|[dwhmsy])$`)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	// Allow negative date offsets like `when -14d` without flag.FlagSet treating them as unknown flags.
	normalized := make([]string, 0, len(args)+1)
	insertedDash := false
	for _, a := range args {
		if !insertedDash && reNegDateOffset.MatchString(strings.ToLower(a)) {
			normalized = append(normalized, "--")
			insertedDash = true
		}
		normalized = append(normalized, a)
	}

	fs := flag.NewFlagSet("when", flag.ContinueOnError)
	fs.SetOutput(stderr)

	configPath := fs.String("config", "", "Path to config file (default ~/.config/when/config.toml)")
	initConfig := fs.Bool("init-config", false, "Create default config file at ~/.config/when/config.toml")
	forceFlag := fs.Bool("force", false, "Overwrite existing config file when used with -init-config")
	sinceFlag := fs.String("since", "", "Show timeline of local activity since window (today, yesterday, 2h, 7d, YYYY-MM-DD)")
	onlyFlag := fs.String("only", "", "Comma-separated source filter for -since (see `when -explain -since today` for all 24 sources)")
	allFlag := fs.Bool("all", false, "Enable all 24 -since sources regardless of config toggles")
	explainFlag := fs.Bool("explain", false, "Explain which probes and data sources `when` uses for the target without running them")
	noHeader := fs.Bool("no-header", false, "Omit table column headers")
	jsonOut := fs.Bool("json", false, "Output structured JSON")
	verbose := fs.Bool("v", false, "Show elapsed probe timing")
	compShell := fs.String("completion", "", "Print shell completion script (zsh or bash)")
	showVersion := fs.Bool("version", false, "Print version and exit")

	fs.Usage = func() {
		fmt.Fprintf(stderr, "Usage: %s [flags] <target> [target...]\n\n", filepath.Base(os.Args[0]))
		fmt.Fprintf(stderr, "Examples:\n")
		fmt.Fprintf(stderr, "  when node                      # Homebrew install/update, history, process\n")
		fmt.Fprintf(stderr, "  when -since today              # Timeline of today's updates, commits & files\n")
		fmt.Fprintf(stderr, "  when '0 9 * * 1-5'             # Next 5 cron trigger times\n")
		fmt.Fprintf(stderr, "  when https://example.com       # TLS certificate expiration\n")
		fmt.Fprintf(stderr, "  when :8080                     # Listening process start time\n")
		fmt.Fprintf(stderr, "  when boot | wake | backup      # System boot, wake, or Time Machine backup\n")
		fmt.Fprintf(stderr, "  when +90d | -14d | tokyo       # Date arithmetic and world clock\n")
		fmt.Fprintf(stderr, "  when 1795099839                # Epoch / ISO timestamp conversion\n\n")
		fmt.Fprintf(stderr, "Flags:\n")
		fs.PrintDefaults()
	}

	if err := fs.Parse(normalized); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	if *showVersion {
		fmt.Fprintf(stdout, "when %s\n", version)
		return 0
	}

	if *compShell != "" {
		return printCompletion(*compShell, stdout, stderr)
	}

	if *initConfig {
		p, err := config.WriteDefault(*configPath, *forceFlag)
		if err != nil {
			fmt.Fprintf(stderr, "when: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "Created config at %s\n", p)
		return 0
	}

	color := false
	termW := 0
	if f, ok := stdout.(*os.File); ok {
		color = shouldUseColor(f)
		if isTTYFile(f) {
			termW = terminalWidth(f)
		}
	}

	if *sinceFlag != "" {
		cfg, err := config.Load(*configPath)
		if err != nil {
			fmt.Fprintf(stderr, "when: %v\n", err)
			return 1
		}
		sources := cfg.Since
		overrideNote := *onlyFlag
		if *allFlag {
			sources = config.AllEnabled()
			overrideNote = "all"
		} else if *onlyFlag != "" {
			filtered, fErr := config.ApplyOnlyFilter(*onlyFlag)
			if fErr != nil {
				fmt.Fprintf(stderr, "when: %v\n", fErr)
				return 2
			}
			sources = filtered
		}
		if *explainFlag {
			plan, pErr := probe.ExplainSince(*sinceFlag, cfg.ConfigPath, sources, cfg.MaxPerSrc, overrideNote)
			if pErr != nil {
				fmt.Fprintf(stderr, "when: %v\n", pErr)
				return 2
			}
			if *jsonOut {
				return writeJSON(stdout, plan)
			}
			renderExplainPlan(stdout, plan, color, termW)
			return 0
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		res, err := probe.RunSince(ctx, *sinceFlag, probe.Options{
			Sources:   &sources,
			MaxPerSrc: cfg.MaxPerSrc,
		})
		cancel()
		if err != nil {
			fmt.Fprintf(stderr, "when: %v\n", err)
			return 2
		}
		if *jsonOut {
			return writeJSON(stdout, res)
		}
		renderResult(stdout, res, color, *verbose, false, !*noHeader, termW)
		return 0
	}

	targets := fs.Args()
	if len(targets) == 0 && isPipedStdin(os.Stdin) {
		targets = readTargets(os.Stdin)
	}
	if len(targets) == 0 {
		fs.Usage()
		return 2
	}

	if *explainFlag {
		var plans []probe.ExplainPlan
		for i, target := range targets {
			plan := probe.Explain(target, probe.Options{})
			if *jsonOut {
				plans = append(plans, plan)
				continue
			}
			if i > 0 {
				fmt.Fprintln(stdout)
			}
			renderExplainPlan(stdout, plan, color, termW)
		}
		if *jsonOut {
			if len(plans) == 1 {
				return writeJSON(stdout, plans[0])
			}
			return writeJSON(stdout, plans)
		}
		return 0
	}

	var results []probe.Result
	exitCode := 0
	for i, target := range targets {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		res := probe.Run(ctx, target, probe.Options{})
		cancel()

		if len(res.Entries) == 0 {
			exitCode = 1
		}
		if *jsonOut {
			results = append(results, res)
			continue
		}
		if i > 0 {
			fmt.Fprintln(stdout)
		}
		renderResult(stdout, res, color, *verbose, len(targets) > 1, !*noHeader, termW)
	}

	if *jsonOut {
		if len(results) == 1 {
			return writeJSON(stdout, results[0])
		}
		return writeJSON(stdout, results)
	}
	return exitCode
}

func renderResult(w io.Writer, res probe.Result, color, verbose, showHeader, showColHeaders bool, termW int) {
	if showHeader {
		fmt.Fprintf(w, "%s=== %s ===%s\n", ansi(color, "1"), res.Target, ansi(color, "0"))
	}
	if len(res.Entries) == 0 {
		fmt.Fprintf(w, "No timestamp or schedule information found for %q.\n", res.Target)
		return
	}

	type row struct {
		source string
		event  string
		when   string
		age    string
		detail string
		col    string
	}

	rows := make([]row, 0, len(res.Entries))
	wSource, wEvent, wWhen, wAge := len("SOURCE"), len("EVENT"), len("WHEN"), len("AGE")
	hasAge := false

	for _, e := range res.Entries {
		whenStr := "-"
		if e.Time != nil {
			whenStr = e.Time.Format("2006-01-02 15:04:05 MST")
		}
		r := row{
			source: e.Tag,
			event:  e.Label,
			when:   whenStr,
			age:    e.Relative,
			detail: e.Detail,
			col:    tagColor(e.Tag),
		}
		if r.event == "" {
			r.event = "-"
		}
		if r.age != "" {
			hasAge = true
		}
		if len(r.source) > wSource {
			wSource = len(r.source)
		}
		if len(r.event) > wEvent {
			wEvent = len(r.event)
		}
		if len(r.when) > wWhen {
			wWhen = len(r.when)
		}
		if len(r.age) > wAge {
			wAge = len(r.age)
		}
		rows = append(rows, r)
	}

	prefixWidth := wSource + 2 + wEvent + 2 + wWhen + 2
	if hasAge {
		prefixWidth += wAge + 2
	}
	detailWidth := 0
	if termW > 0 && termW-prefixWidth >= 20 {
		detailWidth = termW - prefixWidth
	}
	indent := strings.Repeat(" ", prefixWidth)

	if showColHeaders {
		if hasAge {
			fmt.Fprintf(w, "%s%-*s  %-*s  %-*s  %-*s  %s%s\n",
				ansi(color, "2;4"), wSource, "SOURCE", wEvent, "EVENT", wWhen, "WHEN", wAge, "AGE", "DETAILS", ansi(color, "0"))
		} else {
			fmt.Fprintf(w, "%s%-*s  %-*s  %-*s  %s%s\n",
				ansi(color, "2;4"), wSource, "SOURCE", wEvent, "EVENT", wWhen, "WHEN", "DETAILS", ansi(color, "0"))
		}
	}

	for _, r := range rows {
		lines := wrapText(r.detail, detailWidth)
		first := ""
		if len(lines) > 0 {
			first = lines[0]
		}
		if hasAge {
			ageText := r.age
			if ageText == "" {
				ageText = "-"
			}
			fmt.Fprintf(w, "%s%-*s%s  %s%-*s%s  %-*s  %s%-*s%s  %s\n",
				ansi(color, r.col), wSource, r.source, ansi(color, "0"),
				ansi(color, "1"), wEvent, r.event, ansi(color, "0"),
				wWhen, r.when,
				ansi(color, "33"), wAge, ageText, ansi(color, "0"),
				first)
		} else {
			fmt.Fprintf(w, "%s%-*s%s  %s%-*s%s  %-*s  %s\n",
				ansi(color, r.col), wSource, r.source, ansi(color, "0"),
				ansi(color, "1"), wEvent, r.event, ansi(color, "0"),
				wWhen, r.when,
				first)
		}
		for _, cont := range lines[1:] {
			fmt.Fprintf(w, "%s%s\n", indent, cont)
		}
	}

	if verbose {
		fmt.Fprintf(w, "%s[%.2fms]%s\n", ansi(color, "2"), res.ElapsedMs, ansi(color, "0"))
	}
}

func renderExplainPlan(w io.Writer, plan probe.ExplainPlan, color bool, termW int) {
	fmt.Fprintf(w, "%sTarget:%s  %s\n", ansi(color, "1"), ansi(color, "0"), plan.Target)
	fmt.Fprintf(w, "%sRoute:%s   %s%s%s\n", ansi(color, "1"), ansi(color, "0"), ansi(color, "36"), plan.Route, ansi(color, "0"))
	if plan.Summary != "" {
		fmt.Fprintf(w, "%sSummary:%s %s\n", ansi(color, "1"), ansi(color, "0"), plan.Summary)
	}
	if len(plan.Steps) > 0 {
		fmt.Fprintf(w, "\n%sProbes:%s\n", ansi(color, "1"), ansi(color, "0"))
		wTag, wSrc := 0, 0
		for _, s := range plan.Steps {
			if len(s.Tag)+2 > wTag {
				wTag = len(s.Tag) + 2
			}
			if len(s.Source) > wSrc {
				wSrc = len(s.Source)
			}
		}
		prefixWidth := 2 + wTag + 2 + wSrc + 2
		detailWidth := 0
		if termW > 0 && termW-prefixWidth >= 24 {
			detailWidth = termW - prefixWidth
		}
		indent := strings.Repeat(" ", prefixWidth)
		for _, s := range plan.Steps {
			tag := fmt.Sprintf("[%s]", s.Tag)
			lines := wrapText(s.Detail, detailWidth)
			first := ""
			if len(lines) > 0 {
				first = lines[0]
			}
			fmt.Fprintf(w, "  %s%-*s%s  %s%-*s%s  %s\n",
				ansi(color, tagColor(s.Tag)), wTag, tag, ansi(color, "0"),
				ansi(color, "1"), wSrc, s.Source, ansi(color, "0"),
				first)
			for _, cont := range lines[1:] {
				fmt.Fprintf(w, "%s%s\n", indent, cont)
			}
		}
	}
	if len(plan.Disabled) > 0 {
		fmt.Fprintf(w, "\n%sDisabled in config:%s %s\n", ansi(color, "2"), ansi(color, "0"), strings.Join(plan.Disabled, ", "))
	}
}

// wrapText wraps s to maxWidth columns on word boundaries, hard-breaking only
// tokens longer than maxWidth. If maxWidth <= 0, s is returned as a single line.
func wrapText(s string, maxWidth int) []string {
	if maxWidth <= 0 || len(s) <= maxWidth {
		return []string{s}
	}
	words := strings.Fields(s)
	if len(words) == 0 {
		return []string{""}
	}
	var lines []string
	cur := ""
	for _, w := range words {
		if cur == "" {
			if len(w) <= maxWidth {
				cur = w
			} else {
				for len(w) > maxWidth {
					lines = append(lines, w[:maxWidth])
					w = w[maxWidth:]
				}
				cur = w
			}
			continue
		}
		if len(cur)+1+len(w) <= maxWidth {
			cur += " " + w
			continue
		}
		lines = append(lines, cur)
		if len(w) <= maxWidth {
			cur = w
		} else {
			for len(w) > maxWidth {
				lines = append(lines, w[:maxWidth])
				w = w[maxWidth:]
			}
			cur = w
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

func isTTYFile(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

func tagColor(tag string) string {
	switch tag {
	case "brew", "cask", "pkg", "bin", "python", "cargo", "npm":
		return "32"
	case "git":
		return "35"
	case "history", "download", "desktop", "dotfile", "doc", "screen":
		return "36"
	case "cron", "launchd", "http":
		return "34"
	case "cert", "domain", "ssh", "crash", "trash":
		return "31"
	case "proc", "system", "backup":
		return "33"
	default:
		return "36"
	}
}

func writeJSON(w io.Writer, v any) int {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return 1
	}
	return 0
}

func shouldUseColor(f *os.File) bool {
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

func ansi(enabled bool, code string) string {
	if !enabled {
		return ""
	}
	return "\033[" + code + "m"
}

func isPipedStdin(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) == 0
}

func readTargets(r io.Reader) []string {
	var out []string
	scanner := bufio.NewScanner(io.LimitReader(r, 64*1024))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}
