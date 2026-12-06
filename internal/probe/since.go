package probe

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/msjurset/when/internal/config"
)

// RunSince collects a cross-cutting timeline of local activity since a cutoff window,
// running only the sources enabled in opts.Sources (or config.Default().Since if nil).
func RunSince(ctx context.Context, sinceSpec string, opts Options) (Result, error) {
	start := time.Now()
	now := opts.Now
	if now.IsZero() {
		now = start
	}
	if opts.CWD == "" {
		opts.CWD, _ = os.Getwd()
	}
	if opts.HistoryFile == "" {
		opts.HistoryFile = defaultHistoryFile()
	}
	if len(opts.CellarDirs) == 0 {
		opts.CellarDirs = defaultCellarDirs()
	}
	maxPer := opts.MaxPerSrc
	if maxPer <= 0 {
		maxPer = 15
	}
	src := config.Default().Since
	if opts.Sources != nil {
		src = *opts.Sources
	}

	cutoff, err := ParseSince(now, sinceSpec)
	if err != nil {
		return Result{}, err
	}

	home, _ := os.UserHomeDir()
	res := Result{Target: "since " + sinceSpec}

	var (
		wg sync.WaitGroup
		mu sync.Mutex
	)
	add := func(entries []Entry) {
		if len(entries) == 0 {
			return
		}
		mu.Lock()
		res.Entries = append(res.Entries, entries...)
		mu.Unlock()
	}
	launch := func(enabled bool, fn func() []Entry) {
		if !enabled {
			return
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			add(fn())
		}()
	}

	// Default ON (high-signal)
	launch(src.Brew, func() []Entry { return limitEntries(probeBrewSince(now, cutoff, opts.CellarDirs), maxPer) })
	launch(src.Git, func() []Entry { return limitEntries(probeGitSinceWorkspace(ctx, now, cutoff, opts.CWD, maxPer), maxPer) })
	launch(src.Files, func() []Entry { return limitEntries(probeDirFilesSince(now, cutoff, opts.CWD, "file", "modified", maxPer), maxPer) })
	launch(src.Downloads && home != "", func() []Entry {
		return limitEntries(probeDirFilesSince(now, cutoff, filepath.Join(home, "Downloads"), "download", "added", maxPer), maxPer)
	})
	launch(src.History, func() []Entry { return probeHistorySummarySince(now, cutoff, opts.HistoryFile) })
	launch(src.Apps && runtime.GOOS == "darwin", func() []Entry { return limitEntries(probeAppsSince(now, cutoff), maxPer) })
	launch(src.System, func() []Entry { return filterSince(probeBoot(ctx, now), cutoff) })
	launch(src.Backup && runtime.GOOS == "darwin", func() []Entry { return filterSince(probeBackup(ctx, now), cutoff) })

	// Default OFF (opt-in / lower-signal)
	launch(src.Desktop && home != "", func() []Entry {
		return limitEntries(probeDirFilesSince(now, cutoff, filepath.Join(home, "Desktop"), "desktop", "modified", maxPer), maxPer)
	})
	launch(src.Wake && runtime.GOOS == "darwin", func() []Entry { return filterSince(probeWakeSleep(ctx, now, "wake"), cutoff) })
	launch(src.Sleep && runtime.GOOS == "darwin", func() []Entry { return filterSince(probeWakeSleep(ctx, now, "sleep"), cutoff) })
	launch(src.Launchd && runtime.GOOS == "darwin", func() []Entry { return limitEntries(probeLaunchdSince(now, cutoff, home), maxPer) })
	launch(src.BrewCasks, func() []Entry { return limitEntries(probeBrewCasksSince(now, cutoff), maxPer) })
	launch(src.SSH && home != "", func() []Entry {
		return limitEntries(probeDirFilesSince(now, cutoff, filepath.Join(home, ".ssh"), "ssh", "modified", maxPer), maxPer)
	})
	launch(src.Dotfiles && home != "", func() []Entry { return limitEntries(probeDotfilesSince(now, cutoff, home), maxPer) })
	launch(src.Crashes && runtime.GOOS == "darwin", func() []Entry { return limitEntries(probeCrashesSince(now, cutoff, home), maxPer) })
	launch(src.MacUpdates && runtime.GOOS == "darwin", func() []Entry { return limitEntries(probeMacUpdatesSince(now, cutoff), maxPer) })
	launch(src.Screenshots && home != "", func() []Entry { return limitEntries(probeScreenshotsSince(ctx, now, cutoff, home), maxPer) })
	launch(src.Trash && home != "", func() []Entry {
		return limitEntries(probeDirFilesSince(now, cutoff, filepath.Join(home, ".Trash"), "trash", "trashed", maxPer), maxPer)
	})
	launch(src.Documents && home != "", func() []Entry {
		return limitEntries(probeDirFilesSince(now, cutoff, filepath.Join(home, "Documents"), "doc", "modified", maxPer), maxPer)
	})
	launch(src.LocalBin && home != "", func() []Entry { return limitEntries(probeLocalBinSince(now, cutoff, home), maxPer) })
	launch(src.PythonTools && home != "", func() []Entry { return limitEntries(probePythonToolsSince(now, cutoff, home), maxPer) })
	launch(src.CargoBins && home != "", func() []Entry {
		return limitEntries(probeDirFilesSince(now, cutoff, filepath.Join(home, ".cargo", "bin"), "cargo", "installed", maxPer), maxPer)
	})
	launch(src.NodeGlobals, func() []Entry { return limitEntries(probeNodeGlobalsSince(now, cutoff), maxPer) })

	wg.Wait()

	sort.SliceStable(res.Entries, func(i, j int) bool {
		ti, tj := res.Entries[i].Time, res.Entries[j].Time
		if ti != nil && tj != nil && !ti.Equal(*tj) {
			return ti.After(*tj)
		}
		return tagOrder(res.Entries[i].Tag) < tagOrder(res.Entries[j].Tag)
	})

	res.ElapsedMs = float64(time.Since(start).Microseconds()) / 1000.0
	return res, nil
}

func filterSince(entries []Entry, cutoff time.Time) []Entry {
	var out []Entry
	for _, e := range entries {
		if e.Time != nil && !e.Time.Before(cutoff) {
			out = append(out, e)
		}
	}
	return out
}

func limitEntries(entries []Entry, max int) []Entry {
	if max <= 0 || len(entries) <= max {
		return entries
	}
	sort.SliceStable(entries, func(i, j int) bool {
		ti, tj := entries[i].Time, entries[j].Time
		if ti != nil && tj != nil {
			return ti.After(*tj)
		}
		return false
	})
	return entries[:max]
}

// probeGitSinceWorkspace checks CWD if it's a git repo; otherwise checks 1-level child git repos.
func probeGitSinceWorkspace(ctx context.Context, now, cutoff time.Time, cwd string, maxPer int) []Entry {
	if direct := probeGitSince(ctx, now, cutoff, cwd); len(direct) > 0 {
		return direct
	}
	// If CWD itself is inside a git repo (just with 0 commits since cutoff), stop here.
	tctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	if exec.CommandContext(tctx, "git", "-C", cwd, "rev-parse", "--is-inside-work-tree").Run() == nil {
		return nil
	}

	// Scan 1-level child directories that contain a .git folder
	children, err := os.ReadDir(cwd)
	if err != nil {
		return nil
	}
	var (
		wg  sync.WaitGroup
		mu  sync.Mutex
		all []Entry
	)
	sinceArg := fmt.Sprintf("--since=%d", cutoff.Unix())
	for _, ch := range children {
		if !ch.IsDir() || strings.HasPrefix(ch.Name(), ".") {
			continue
		}
		repoDir := filepath.Join(cwd, ch.Name())
		if _, err := os.Stat(filepath.Join(repoDir, ".git")); err != nil {
			continue
		}
		repoName := ch.Name()
		wg.Add(1)
		go func(dir, name string) {
			defer wg.Done()
			rctx, rcancel := context.WithTimeout(ctx, 400*time.Millisecond)
			defer rcancel()
			out, err := exec.CommandContext(rctx, "git", "-C", dir, "log", "-n", "5", sinceArg, "--format=%ct|%an|%s").Output()
			if err != nil {
				return
			}
			var found []Entry
			for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				if line == "" {
					continue
				}
				if e, ok := parseGitLogLine(now, name, line); ok {
					found = append(found, e)
				}
			}
			if len(found) > 0 {
				mu.Lock()
				all = append(all, found...)
				mu.Unlock()
			}
		}(repoDir, repoName)
	}
	wg.Wait()
	return limitEntries(all, maxPer)
}

func probeDirFilesSince(now, cutoff time.Time, dir, tag, label string, max int) []Entry {
	list, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var entries []Entry
	for _, e := range list {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		mod := info.ModTime()
		if !mod.Before(cutoff) {
			display := name
			if e.IsDir() {
				display += "/"
			}
			entries = append(entries, Entry{
				Tag:      tag,
				Label:    label,
				Time:     &mod,
				Relative: FormatRelative(now, mod),
				Detail:   display,
			})
		}
	}
	return limitEntries(entries, max)
}

func probeHistorySummarySince(now, cutoff time.Time, histPath string) []Entry {
	if histPath == "" {
		return nil
	}
	f, err := os.Open(histPath)
	if err != nil {
		return nil
	}
	defer f.Close()

	cutoffSec := cutoff.Unix()
	counts := make(map[string]int)
	total := 0
	var lastTS time.Time

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, ": ") {
			continue
		}
		semi := strings.IndexByte(line, ';')
		if semi < 0 {
			continue
		}
		meta := line[2:semi]
		colon := strings.IndexByte(meta, ':')
		if colon <= 0 {
			continue
		}
		sec, err := strconv.ParseInt(meta[:colon], 10, 64)
		if err != nil || sec < cutoffSec {
			continue
		}
		cmd := strings.TrimSpace(line[semi+1:])
		if cmd == "" {
			continue
		}
		fields := strings.Fields(cmd)
		if len(fields) == 0 {
			continue
		}
		bin := fields[0]
		if bin == "sudo" && len(fields) > 1 {
			bin = fields[1]
		}
		counts[bin]++
		total++
		t := time.Unix(sec, 0).In(now.Location())
		if t.After(lastTS) {
			lastTS = t
		}
	}
	if total == 0 {
		return nil
	}

	type kv struct {
		k string
		v int
	}
	pairs := make([]kv, 0, len(counts))
	for k, v := range counts {
		pairs = append(pairs, kv{k, v})
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].v != pairs[j].v {
			return pairs[i].v > pairs[j].v
		}
		return pairs[i].k < pairs[j].k
	})
	var top []string
	for i := 0; i < len(pairs) && i < 4; i++ {
		top = append(top, fmt.Sprintf("%s×%d", pairs[i].k, pairs[i].v))
	}

	return []Entry{{
		Tag:      "history",
		Label:    fmt.Sprintf("%d commands", total),
		Time:     &lastTS,
		Relative: FormatRelative(now, lastTS),
		Detail:   "top: " + strings.Join(top, ", "),
	}}
}

func probeAppsSince(now, cutoff time.Time) []Entry {
	list, err := os.ReadDir("/Applications")
	if err != nil {
		return nil
	}
	var entries []Entry
	for _, e := range list {
		if !strings.HasSuffix(e.Name(), ".app") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		mod := info.ModTime()
		if !mod.Before(cutoff) {
			entries = append(entries, Entry{
				Tag:      "app",
				Label:    "updated",
				Time:     &mod,
				Relative: FormatRelative(now, mod),
				Detail:   e.Name(),
			})
		}
	}
	return entries
}

func probeLaunchdSince(now, cutoff time.Time, home string) []Entry {
	dirs := []string{
		filepath.Join(home, "Library", "LaunchAgents"),
		"/Library/LaunchAgents",
		"/Library/LaunchDaemons",
	}
	var entries []Entry
	for _, d := range dirs {
		list, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		for _, f := range list {
			if !strings.HasSuffix(f.Name(), ".plist") {
				continue
			}
			info, err := f.Info()
			if err != nil {
				continue
			}
			mod := info.ModTime()
			if !mod.Before(cutoff) {
				entries = append(entries, Entry{
					Tag:      "launchd",
					Label:    "modified",
					Time:     &mod,
					Relative: FormatRelative(now, mod),
					Detail:   filepath.Join(d, f.Name()),
				})
			}
		}
	}
	return entries
}

func probeBrewCasksSince(now, cutoff time.Time) []Entry {
	var entries []Entry
	for _, caskroom := range []string{"/opt/homebrew/Caskroom", "/usr/local/Caskroom"} {
		list, err := os.ReadDir(caskroom)
		if err != nil {
			continue
		}
		for _, c := range list {
			if !c.IsDir() || strings.HasPrefix(c.Name(), ".") {
				continue
			}
			info, err := c.Info()
			if err != nil {
				continue
			}
			mod := info.ModTime()
			if !mod.Before(cutoff) {
				entries = append(entries, Entry{
					Tag:      "cask",
					Label:    "installed",
					Time:     &mod,
					Relative: FormatRelative(now, mod),
					Detail:   c.Name(),
				})
			}
		}
	}
	return entries
}

func probeDotfilesSince(now, cutoff time.Time, home string) []Entry {
	var entries []Entry
	checkFile := func(p string) {
		info, err := os.Stat(p)
		if err != nil {
			return
		}
		mod := info.ModTime()
		if !mod.Before(cutoff) {
			display := strings.Replace(p, home, "~", 1)
			entries = append(entries, Entry{
				Tag:      "dotfile",
				Label:    "modified",
				Time:     &mod,
				Relative: FormatRelative(now, mod),
				Detail:   display,
			})
		}
	}

	for _, name := range []string{".zshrc", ".zshenv", ".zprofile", ".aliases", ".gitconfig", ".vimrc"} {
		checkFile(filepath.Join(home, name))
	}
	for _, subDir := range []string{filepath.Join(home, ".zsh.d"), filepath.Join(home, ".config")} {
		list, err := os.ReadDir(subDir)
		if err != nil {
			continue
		}
		for _, e := range list {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			checkFile(filepath.Join(subDir, e.Name()))
		}
	}
	return entries
}

func probeCrashesSince(now, cutoff time.Time, home string) []Entry {
	dirs := []string{
		filepath.Join(home, "Library", "Logs", "DiagnosticReports"),
		"/Library/Logs/DiagnosticReports",
	}
	var entries []Entry
	for _, d := range dirs {
		list, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		for _, f := range list {
			name := f.Name()
			if !(strings.HasSuffix(name, ".ips") || strings.HasSuffix(name, ".crash")) {
				continue
			}
			info, err := f.Info()
			if err != nil {
				continue
			}
			mod := info.ModTime()
			if !mod.Before(cutoff) {
				entries = append(entries, Entry{
					Tag:      "crash",
					Label:    "report",
					Time:     &mod,
					Relative: FormatRelative(now, mod),
					Detail:   name,
				})
			}
		}
	}
	return entries
}

var (
	rePlistDict    = regexp.MustCompile(`(?s)<dict>(.*?)</dict>`)
	rePlistDate    = regexp.MustCompile(`<key>date</key>\s*<date>([^<]+)</date>`)
	rePlistName    = regexp.MustCompile(`<key>displayName</key>\s*<string>([^<]+)</string>`)
	rePlistVersion = regexp.MustCompile(`<key>displayVersion</key>\s*<string>([^<]*)</string>`)
)

func probeMacUpdatesSince(now, cutoff time.Time) []Entry {
	data, err := os.ReadFile("/Library/Receipts/InstallHistory.plist")
	if err != nil {
		return nil
	}
	return parseInstallHistoryPlist(now, cutoff, string(data))
}

func parseInstallHistoryPlist(now, cutoff time.Time, xml string) []Entry {
	dicts := rePlistDict.FindAllStringSubmatch(xml, -1)
	var entries []Entry
	for _, d := range dicts {
		body := d[1]
		dm := rePlistDate.FindStringSubmatch(body)
		nm := rePlistName.FindStringSubmatch(body)
		if len(dm) != 2 || len(nm) != 2 {
			continue
		}
		t, err := time.Parse(time.RFC3339, strings.TrimSpace(dm[1]))
		if err != nil {
			continue
		}
		local := t.In(now.Location())
		if local.Before(cutoff) {
			continue
		}
		detail := strings.TrimSpace(nm[1])
		if vm := rePlistVersion.FindStringSubmatch(body); len(vm) == 2 && strings.TrimSpace(vm[1]) != "" {
			detail += " " + strings.TrimSpace(vm[1])
		}
		entries = append(entries, Entry{
			Tag:      "pkg",
			Label:    "installed",
			Time:     &local,
			Relative: FormatRelative(now, local),
			Detail:   detail,
		})
	}
	return entries
}

func probeScreenshotsSince(ctx context.Context, now, cutoff time.Time, home string) []Entry {
	dir := filepath.Join(home, "Desktop")
	if runtime.GOOS == "darwin" {
		tctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
		out, err := exec.CommandContext(tctx, "defaults", "read", "com.apple.screencapture", "location").Output()
		cancel()
		if err == nil {
			loc := strings.TrimSpace(string(out))
			if strings.HasPrefix(loc, "~/") {
				loc = filepath.Join(home, loc[2:])
			}
			if info, sErr := os.Stat(loc); sErr == nil && info.IsDir() {
				dir = loc
			}
		}
	}
	list, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var entries []Entry
	for _, e := range list {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		lower := strings.ToLower(name)
		if !(strings.HasPrefix(lower, "screenshot") || strings.HasPrefix(lower, "screen shot") || strings.HasPrefix(lower, "screen recording")) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		mod := info.ModTime()
		if !mod.Before(cutoff) {
			entries = append(entries, Entry{
				Tag:      "screen",
				Label:    "captured",
				Time:     &mod,
				Relative: FormatRelative(now, mod),
				Detail:   name,
			})
		}
	}
	return entries
}

func probeLocalBinSince(now, cutoff time.Time, home string) []Entry {
	var dirs []string
	seenDir := make(map[string]bool)
	addDir := func(d string) {
		if d == "" {
			return
		}
		clean := filepath.Clean(d)
		if seenDir[clean] {
			return
		}
		seenDir[clean] = true
		dirs = append(dirs, clean)
	}
	addDir(filepath.Join(home, ".local", "bin"))
	addDir(filepath.Join(home, "bin"))
	if gobin := strings.TrimSpace(os.Getenv("GOBIN")); gobin != "" {
		addDir(gobin)
	} else {
		addDir(filepath.Join(home, "go", "bin"))
	}

	seenBin := make(map[string]bool)
	var entries []Entry
	for _, d := range dirs {
		list, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		for _, e := range list {
			if e.IsDir() || strings.HasPrefix(e.Name(), ".") || seenBin[e.Name()] {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			mod := info.ModTime()
			if !mod.Before(cutoff) {
				seenBin[e.Name()] = true
				entries = append(entries, Entry{
					Tag:      "bin",
					Label:    "updated",
					Time:     &mod,
					Relative: FormatRelative(now, mod),
					Detail:   strings.Replace(filepath.Join(d, e.Name()), home, "~", 1),
				})
			}
		}
	}
	return entries
}

func probePythonToolsSince(now, cutoff time.Time, home string) []Entry {
	sources := []struct {
		dir   string
		label string
	}{
		{filepath.Join(home, ".local", "share", "uv", "tools"), "uv tool"},
		{filepath.Join(home, ".local", "pipx", "venvs"), "pipx"},
	}
	var entries []Entry
	for _, s := range sources {
		list, err := os.ReadDir(s.dir)
		if err != nil {
			continue
		}
		for _, e := range list {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			mod := info.ModTime()
			if !mod.Before(cutoff) {
				entries = append(entries, Entry{
					Tag:      "python",
					Label:    s.label,
					Time:     &mod,
					Relative: FormatRelative(now, mod),
					Detail:   e.Name(),
				})
			}
		}
	}
	return entries
}

func probeNodeGlobalsSince(now, cutoff time.Time) []Entry {
	var entries []Entry
	for _, root := range []string{"/opt/homebrew/lib/node_modules", "/usr/local/lib/node_modules"} {
		list, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range list {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			if strings.HasPrefix(e.Name(), "@") {
				scoped, err := os.ReadDir(filepath.Join(root, e.Name()))
				if err != nil {
					continue
				}
				for _, se := range scoped {
					if !se.IsDir() {
						continue
					}
					info, err := se.Info()
					if err != nil {
						continue
					}
					mod := info.ModTime()
					if !mod.Before(cutoff) {
						entries = append(entries, Entry{
							Tag:      "npm",
							Label:    "global",
							Time:     &mod,
							Relative: FormatRelative(now, mod),
							Detail:   e.Name() + "/" + se.Name(),
						})
					}
				}
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			mod := info.ModTime()
			if !mod.Before(cutoff) {
				entries = append(entries, Entry{
					Tag:      "npm",
					Label:    "global",
					Time:     &mod,
					Relative: FormatRelative(now, mod),
					Detail:   e.Name(),
				})
			}
		}
	}
	return entries
}
