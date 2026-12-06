package probe

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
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
)

// Run dispatches concurrent local probes for target and returns aggregated timestamped results.
func Run(ctx context.Context, target string, opts Options) Result {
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

	res := Result{Target: target}

	// Fast-path: deterministic non-IO formats (cron, date math, epoch/ISO, timezone)
	if entries := probeCron(now, target); len(entries) > 0 {
		res.Entries = entries
		res.ElapsedMs = float64(time.Since(start).Microseconds()) / 1000.0
		return res
	}
	if entries := probeDateMath(now, target); len(entries) > 0 {
		res.Entries = entries
		res.ElapsedMs = float64(time.Since(start).Microseconds()) / 1000.0
		return res
	}
	if entries := probeTimestamp(now, target); len(entries) > 0 {
		res.Entries = entries
		res.ElapsedMs = float64(time.Since(start).Microseconds()) / 1000.0
		return res
	}
	if entries := probeTimezone(now, target); len(entries) > 0 {
		res.Entries = entries
		res.ElapsedMs = float64(time.Since(start).Microseconds()) / 1000.0
		return res
	}

	// System event keywords: boot, wake, sleep, backup
	lower := strings.ToLower(strings.TrimSpace(target))
	switch lower {
	case "boot", "uptime":
		res.Entries = probeBoot(ctx, now)
		res.ElapsedMs = float64(time.Since(start).Microseconds()) / 1000.0
		return res
	case "wake", "sleep":
		res.Entries = probeWakeSleep(ctx, now, lower)
		res.ElapsedMs = float64(time.Since(start).Microseconds()) / 1000.0
		return res
	case "backup", "timemachine":
		res.Entries = probeBackup(ctx, now)
		res.ElapsedMs = float64(time.Since(start).Microseconds()) / 1000.0
		return res
	case "cron", "jobs", "crontab":
		res.Entries = probeAllScheduledJobs(ctx, now)
		res.ElapsedMs = float64(time.Since(start).Microseconds()) / 1000.0
		return res
	}

	// Web / Domain / TLS URL probe (https://..., http://..., tls://..., or bare domain like github.com)
	if strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "tls://") || looksLikeDomain(target, opts.CWD) {
		res.Entries = probeWebAndDomain(ctx, now, target)
		res.ElapsedMs = float64(time.Since(start).Microseconds()) / 1000.0
		return res
	}

	// Port or PID probe (:8080, pid:1234)
	if strings.HasPrefix(target, ":") && isAllDigits(target[1:]) {
		res.Entries = probePort(ctx, now, target[1:])
		res.ElapsedMs = float64(time.Since(start).Microseconds()) / 1000.0
		return res
	}
	if strings.HasPrefix(lower, "pid:") && isAllDigits(target[4:]) {
		res.Entries = probePID(ctx, now, target[4:])
		res.ElapsedMs = float64(time.Since(start).Microseconds()) / 1000.0
		return res
	}

	// Concurrent fan-out across applicable local probes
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

	// 1. Local file / directory / TLS cert file + git log
	wg.Add(1)
	go func() {
		defer wg.Done()
		add(probeFileAndGit(ctx, now, target, opts.CWD))
	}()

	// 2. Git ref (branch / tag / commit SHA) in CWD
	wg.Add(1)
	go func() {
		defer wg.Done()
		add(probeGitRef(ctx, now, target, opts.CWD))
	}()

	// 3. Homebrew Cellar INSTALL_RECEIPT.json
	wg.Add(1)
	go func() {
		defer wg.Done()
		add(probeBrewFormula(now, target, opts.CellarDirs))
	}()

	// 4. Shell history (~/.zsh_history)
	wg.Add(1)
	go func() {
		defer wg.Done()
		add(probeHistory(now, target, opts.HistoryFile))
	}()

	// 5. Running process by name
	if !strings.ContainsAny(target, "/ \t") {
		wg.Add(1)
		go func() {
			defer wg.Done()
			add(probeProcessName(ctx, now, target))
		}()
	}

	// 6. LaunchAgents / LaunchDaemons schedule
	if runtime.GOOS == "darwin" && !strings.ContainsAny(target, " \t") {
		wg.Add(1)
		go func() {
			defer wg.Done()
			add(probeLaunchd(now, target))
		}()
	}

	// 7. macOS /Applications Spotlight dates
	if runtime.GOOS == "darwin" && !strings.ContainsAny(target, " \t") {
		wg.Add(1)
		go func() {
			defer wg.Done()
			add(probeMacApp(ctx, now, target))
		}()
	}

	// 8. Matching active crontab jobs (e.g. `when jrnl`, `when ditto`, `when update-homebrew`)
	wg.Add(1)
	go func() {
		defer wg.Done()
		add(probeCrontabMatch(ctx, now, target))
	}()

	wg.Wait()

	// Stable ordering by tag priority so output is deterministic and easy to scan
	sort.SliceStable(res.Entries, func(i, j int) bool {
		return tagOrder(res.Entries[i].Tag) < tagOrder(res.Entries[j].Tag)
	})

	res.ElapsedMs = float64(time.Since(start).Microseconds()) / 1000.0
	return res
}

// RunSince is implemented in since.go.

func tagOrder(tag string) int {
	switch tag {
	case "file":
		return 1
	case "cert":
		return 2
	case "domain":
		return 3
	case "http":
		return 4
	case "git":
		return 5
	case "brew":
		return 6
	case "app":
		return 7
	case "proc":
		return 8
	case "cron":
		return 9
	case "launchd":
		return 10
	case "history":
		return 11
	default:
		return 12
	}
}

func defaultHistoryFile() string {
	if h := strings.TrimSpace(os.Getenv("HISTFILE")); h != "" {
		return h
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".zsh_history")
}

func defaultCellarDirs() []string {
	var dirs []string
	for _, d := range []string{"/opt/homebrew/Cellar", "/usr/local/Cellar"} {
		if info, err := os.Stat(d); err == nil && info.IsDir() {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

// --- 1. File, Directory, Local Cert & Git Log ---

func probeFileAndGit(ctx context.Context, now time.Time, target, cwd string) []Entry {
	path := target
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, path[2:])
		}
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}

	var entries []Entry
	mod := info.ModTime()
	entries = append(entries, Entry{
		Tag:      "file",
		Label:    "modified",
		Time:     &mod,
		Relative: FormatRelative(now, mod),
		Detail:   target,
	})

	if birth, ok := fileBirthTime(info); ok {
		entries = append(entries, Entry{
			Tag:      "file",
			Label:    "created",
			Time:     &birth,
			Relative: FormatRelative(now, birth),
			Detail:   target,
		})
	}

	// If it looks like a PEM/CRT certificate file, parse X.509 expiry
	lower := strings.ToLower(path)
	if !info.IsDir() && (strings.HasSuffix(lower, ".pem") || strings.HasSuffix(lower, ".crt") || strings.HasSuffix(lower, ".cer")) {
		entries = append(entries, probeCertFile(now, path)...)
	}

	// Last git commit touching this path
	tctx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(tctx, "git", "-C", cwd, "log", "-1", "--format=%ct|%an|%s", "--", target)
	if out, err := cmd.Output(); err == nil {
		if e, ok := parseGitLogLine(now, "last commit", strings.TrimSpace(string(out))); ok {
			entries = append(entries, e)
		}
	}
	return entries
}

func probeCertFile(now time.Time, path string) []Entry {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	block, _ := pem.Decode(data)
	var der []byte
	if block != nil {
		der = block.Bytes
	} else {
		der = data
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil
	}
	return formatCertEntries(now, cert)
}

func probeTLSURL(ctx context.Context, now time.Time, raw string) []Entry {
	normalized := raw
	if strings.HasPrefix(strings.ToLower(normalized), "tls://") {
		normalized = "https://" + normalized[6:]
	}
	u, err := url.Parse(normalized)
	if err != nil || u.Host == "" {
		return nil
	}
	host := u.Host
	if !strings.Contains(host, ":") {
		host += ":443"
	}

	dialer := &net.Dialer{Timeout: 2 * time.Second}
	conn, err := tls.DialWithDialer(dialer, "tcp", host, &tls.Config{MinVersion: tls.VersionTLS12})
	if err != nil {
		return []Entry{{
			Tag:    "cert",
			Label:  "error",
			Detail: fmt.Sprintf("TLS connect to %s failed: %v", host, err),
		}}
	}
	defer conn.Close()

	certs := conn.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return nil
	}
	return formatCertEntries(now, certs[0])
}

var reDomainLike = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?(\.[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?)+$`)

// looksLikeDomain returns true for bare domain names (e.g. "github.com") that do
// not match an existing local file or common file extension.
func looksLikeDomain(target, cwd string) bool {
	if !reDomainLike.MatchString(target) {
		return false
	}
	if _, err := os.Stat(target); err == nil {
		return false
	}
	if cwd != "" {
		if _, err := os.Stat(filepath.Join(cwd, target)); err == nil {
			return false
		}
	}
	// Avoid treating common source/config filenames as domains
	lower := strings.ToLower(target)
	for _, ext := range []string{
		".go", ".md", ".txt", ".json", ".yaml", ".yml", ".toml", ".sh", ".zsh",
		".py", ".js", ".ts", ".rs", ".rb", ".c", ".h", ".cpp", ".swift", ".java",
		".pem", ".crt", ".cer", ".key", ".log", ".env", ".plist", ".xml", ".html",
		".css", ".sql", ".csv", ".tar", ".gz", ".zip", ".png", ".jpg", ".pdf", ".1",
	} {
		if strings.HasSuffix(lower, ext) {
			return false
		}
	}
	// Require a TLD of at least 2 alpha characters
	dot := strings.LastIndexByte(lower, '.')
	tld := lower[dot+1:]
	if len(tld) < 2 || len(tld) > 24 {
		return false
	}
	for i := 0; i < len(tld); i++ {
		if tld[i] < 'a' || tld[i] > 'z' {
			return false
		}
	}
	return true
}

func probeWebAndDomain(ctx context.Context, now time.Time, raw string) []Entry {
	lower := strings.ToLower(strings.TrimSpace(raw))
	isHTTP := strings.HasPrefix(lower, "http://")
	isTLSOnly := strings.HasPrefix(lower, "tls://")

	normalized := raw
	if !strings.Contains(normalized, "://") {
		normalized = "https://" + normalized
	} else if isTLSOnly {
		normalized = "https://" + raw[6:]
	}
	u, err := url.Parse(normalized)
	if err != nil || u.Hostname() == "" {
		return nil
	}
	host := u.Hostname()
	rootDomain := registrableDomain(host)

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		entries []Entry
	)
	add := func(list []Entry) {
		if len(list) == 0 {
			return
		}
		mu.Lock()
		entries = append(entries, list...)
		mu.Unlock()
	}

	// 1. RDAP domain registration / renewal / expiration
	wg.Add(1)
	go func() {
		defer wg.Done()
		add(probeRDAPDomain(ctx, now, rootDomain))
	}()

	// 2. TLS certificate (always for https://, tls://, bare domain, and also for http:// host on 443)
	wg.Add(1)
	go func() {
		defer wg.Done()
		tlsTarget := "https://" + u.Host
		if isHTTP && u.Port() == "80" {
			tlsTarget = "https://" + host
		}
		certEntries := probeTLSURL(ctx, now, tlsTarget)
		// If plain http:// has no HTTPS listener on 443, suppress TLS error noise
		if isHTTP && len(certEntries) == 1 && certEntries[0].Label == "error" {
			return
		}
		add(certEntries)
	}()

	// 3. HTTP HEAD headers (Last-Modified / Expires) when http:// or https:// was explicitly given
	if !isTLSOnly && (isHTTP || strings.HasPrefix(lower, "https://")) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			add(probeHTTPHead(ctx, now, raw))
		}()
	}

	wg.Wait()

	sort.SliceStable(entries, func(i, j int) bool {
		return tagOrder(entries[i].Tag) < tagOrder(entries[j].Tag)
	})
	return entries
}

func registrableDomain(host string) string {
	parts := strings.Split(strings.ToLower(strings.TrimSuffix(host, ".")), ".")
	if len(parts) <= 2 {
		return strings.Join(parts, ".")
	}
	// Handle common 2-label public suffixes (co.uk, com.au, co.jp, org.uk, etc.)
	last2 := parts[len(parts)-2] + "." + parts[len(parts)-1]
	switch last2 {
	case "co.uk", "org.uk", "ac.uk", "gov.uk", "com.au", "net.au", "org.au", "co.jp", "ne.jp", "co.nz", "com.br", "co.in":
		if len(parts) >= 3 {
			return strings.Join(parts[len(parts)-3:], ".")
		}
	}
	return strings.Join(parts[len(parts)-2:], ".")
}

func probeRDAPDomain(ctx context.Context, now time.Time, domain string) []Entry {
	tctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(tctx, http.MethodGet, "https://rdap.org/domain/"+url.PathEscape(domain), nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Accept", "application/rdap+json, application/json")
	req.Header.Set("User-Agent", "when-cli/0.3")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}

	var payload struct {
		LDHName string `json:"ldhName"`
		Events  []struct {
			Action string `json:"eventAction"`
			Date   string `json:"eventDate"`
		} `json:"events"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256*1024)).Decode(&payload); err != nil {
		return nil
	}

	name := strings.ToLower(payload.LDHName)
	if name == "" {
		name = domain
	}

	var entries []Entry
	for _, ev := range payload.Events {
		action := strings.ToLower(strings.TrimSpace(ev.Action))
		var label string
		switch action {
		case "registration":
			label = "registered"
		case "expiration":
			label = "expires"
		case "last changed":
			label = "updated"
		default:
			continue
		}
		t, err := time.Parse(time.RFC3339, strings.TrimSpace(ev.Date))
		if err != nil {
			continue
		}
		local := t.In(now.Location())
		entries = append(entries, Entry{
			Tag:      "domain",
			Label:    label,
			Time:     &local,
			Relative: FormatRelative(now, local),
			Detail:   name,
		})
	}
	return entries
}

func probeHTTPHead(ctx context.Context, now time.Time, rawURL string) []Entry {
	tctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()

	req, err := http.NewRequestWithContext(tctx, http.MethodHead, rawURL, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "when-cli/0.3")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()

	var entries []Entry
	if lm := resp.Header.Get("Last-Modified"); lm != "" {
		if t, err := http.ParseTime(lm); err == nil {
			local := t.In(now.Location())
			entries = append(entries, Entry{
				Tag:      "http",
				Label:    "last-modified",
				Time:     &local,
				Relative: FormatRelative(now, local),
				Detail:   resp.Request.URL.String(),
			})
		}
	}
	if exp := resp.Header.Get("Expires"); exp != "" {
		if t, err := http.ParseTime(exp); err == nil && t.Year() > 1990 {
			local := t.In(now.Location())
			entries = append(entries, Entry{
				Tag:      "http",
				Label:    "http expires",
				Time:     &local,
				Relative: FormatRelative(now, local),
				Detail:   resp.Request.URL.String(),
			})
		}
	}
	return entries
}

func formatCertEntries(now time.Time, cert *x509.Certificate) []Entry {
	notAfter := cert.NotAfter.In(now.Location())
	notBefore := cert.NotBefore.In(now.Location())
	status := "valid"
	if now.After(notAfter) {
		status = "EXPIRED"
	}
	subject := cert.Subject.CommonName
	if subject == "" && len(cert.DNSNames) > 0 {
		subject = cert.DNSNames[0]
	}
	return []Entry{
		{
			Tag:      "cert",
			Label:    "expires",
			Time:     &notAfter,
			Relative: FormatRelative(now, notAfter),
			Detail:   fmt.Sprintf("[%s] CN=%s", status, subject),
		},
		{
			Tag:      "cert",
			Label:    "issued",
			Time:     &notBefore,
			Relative: FormatRelative(now, notBefore),
			Detail:   fmt.Sprintf("Issuer=%s", cert.Issuer.CommonName),
		},
	}
}

// --- 2. Git Ref Probe ---

func probeGitRef(ctx context.Context, now time.Time, target, cwd string) []Entry {
	if target == "." || target == ".." || strings.Contains(target, " ") {
		return nil
	}
	tctx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	verify := exec.CommandContext(tctx, "git", "-C", cwd, "rev-parse", "--verify", "--quiet", target+"^{commit}")
	if err := verify.Run(); err != nil {
		return nil
	}
	cmd := exec.CommandContext(tctx, "git", "-C", cwd, "log", "-1", "--format=%ct|%an|%s", target)
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	e, ok := parseGitLogLine(now, "ref "+target, strings.TrimSpace(string(out)))
	if !ok {
		return nil
	}
	return []Entry{e}
}

func parseGitLogLine(now time.Time, label, line string) (Entry, bool) {
	parts := strings.SplitN(line, "|", 3)
	if len(parts) < 3 {
		return Entry{}, false
	}
	sec, err := strconv.ParseInt(strings.TrimSpace(parts[0]), 10, 64)
	if err != nil {
		return Entry{}, false
	}
	t := time.Unix(sec, 0).In(now.Location())
	return Entry{
		Tag:      "git",
		Label:    label,
		Time:     &t,
		Relative: FormatRelative(now, t),
		Detail:   fmt.Sprintf("%s — %s", parts[1], parts[2]),
	}, true
}

// --- 3. Homebrew Receipt Probe ---

type brewReceipt struct {
	Time int64 `json:"time"`
}

func probeBrewFormula(now time.Time, target string, cellarDirs []string) []Entry {
	if strings.ContainsAny(target, "/ \t") {
		return nil
	}
	for _, cellar := range cellarDirs {
		pkgDir := filepath.Join(cellar, target)
		versions, err := os.ReadDir(pkgDir)
		if err != nil || len(versions) == 0 {
			continue
		}
		var latestTime time.Time
		var latestVer string
		for _, v := range versions {
			if !v.IsDir() {
				continue
			}
			receiptPath := filepath.Join(pkgDir, v.Name(), "INSTALL_RECEIPT.json")
			data, err := os.ReadFile(receiptPath)
			if err != nil {
				continue
			}
			var rec brewReceipt
			if json.Unmarshal(data, &rec) == nil && rec.Time > 0 {
				t := time.Unix(rec.Time, 0).In(now.Location())
				if t.After(latestTime) {
					latestTime = t
					latestVer = v.Name()
				}
			}
		}
		if !latestTime.IsZero() {
			ts := latestTime
			return []Entry{{
				Tag:      "brew",
				Label:    "installed",
				Time:     &ts,
				Relative: FormatRelative(now, ts),
				Detail:   fmt.Sprintf("%s %s (%s)", target, latestVer, filepath.Join(pkgDir, latestVer)),
			}}
		}
	}
	return nil
}

func probeBrewSince(now, cutoff time.Time, cellarDirs []string) []Entry {
	var entries []Entry
	for _, cellar := range cellarDirs {
		pkgs, err := os.ReadDir(cellar)
		if err != nil {
			continue
		}
		for _, pkg := range pkgs {
			if !pkg.IsDir() {
				continue
			}
			pkgDir := filepath.Join(cellar, pkg.Name())
			versions, err := os.ReadDir(pkgDir)
			if err != nil {
				continue
			}
			var latestTime time.Time
			var latestVer string
			for _, v := range versions {
				if !v.IsDir() {
					continue
				}
				data, err := os.ReadFile(filepath.Join(pkgDir, v.Name(), "INSTALL_RECEIPT.json"))
				if err != nil {
					continue
				}
				var rec brewReceipt
				if json.Unmarshal(data, &rec) == nil && rec.Time > 0 {
					t := time.Unix(rec.Time, 0).In(now.Location())
					if t.After(latestTime) {
						latestTime = t
						latestVer = v.Name()
					}
				}
			}
			if !latestTime.IsZero() && !latestTime.Before(cutoff) {
				ts := latestTime
				entries = append(entries, Entry{
					Tag:      "brew",
					Label:    "installed",
					Time:     &ts,
					Relative: FormatRelative(now, ts),
					Detail:   pkg.Name() + " " + latestVer,
				})
			}
		}
	}
	return entries
}

// --- 4. Zsh History Probe ---

func probeHistory(now time.Time, target, histPath string) []Entry {
	if histPath == "" || strings.TrimSpace(target) == "" {
		return nil
	}
	f, err := os.Open(histPath)
	if err != nil {
		return nil
	}
	defer f.Close()

	needle := strings.ToLower(strings.TrimSpace(target))
	isSingleWord := !strings.ContainsAny(needle, " \t")

	type histMatch struct {
		ts  time.Time
		cmd string
	}
	var (
		count  int
		first  histMatch
		recent []histMatch
	)

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		// Zsh EXTENDED_HISTORY format: ": 1795099839:0;command..."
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
		if err != nil || sec <= 0 {
			continue
		}
		cmd := strings.TrimSpace(line[semi+1:])
		if cmd == "" || strings.HasPrefix(cmd, "when ") || cmd == "when" {
			continue
		}

		lowerCmd := strings.ToLower(cmd)
		matched := false
		if isSingleWord {
			fields := strings.Fields(lowerCmd)
			if len(fields) > 0 && (fields[0] == needle || (fields[0] == "sudo" && len(fields) > 1 && fields[1] == needle)) {
				matched = true
			}
		} else if strings.Contains(lowerCmd, needle) {
			matched = true
		}

		if !matched {
			continue
		}

		m := histMatch{ts: time.Unix(sec, 0).In(now.Location()), cmd: cmd}
		if count == 0 {
			first = m
		}
		count++
		recent = append(recent, m)
		if len(recent) > 3 {
			recent = recent[1:]
		}
	}

	if count == 0 {
		return nil
	}

	last := recent[len(recent)-1]
	entries := []Entry{
		{
			Tag:      "history",
			Label:    fmt.Sprintf("last (%d runs)", count),
			Time:     &last.ts,
			Relative: FormatRelative(now, last.ts),
			Detail:   truncate(last.cmd, 72),
		},
	}
	if count > 1 {
		entries = append(entries, Entry{
			Tag:      "history",
			Label:    "first",
			Time:     &first.ts,
			Relative: FormatRelative(now, first.ts),
			Detail:   truncate(first.cmd, 72),
		})
	}
	return entries
}

// --- 5. Process & Port Start Time Probe ---

func probePort(ctx context.Context, now time.Time, port string) []Entry {
	tctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(tctx, "lsof", "-nP", "-i", ":"+port, "-sTCP:LISTEN").Output()
	if err != nil || len(out) == 0 {
		// Retry without TCP:LISTEN filter (for UDP or non-listening sockets)
		out, err = exec.CommandContext(tctx, "lsof", "-nP", "-i", ":"+port).Output()
		if err != nil || len(out) == 0 {
			return nil
		}
	}
	seen := make(map[string]bool)
	var entries []Entry
	for i, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if i == 0 {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pid := fields[1]
		if seen[pid] || !isAllDigits(pid) {
			continue
		}
		seen[pid] = true
		entries = append(entries, probePID(ctx, now, pid)...)
	}
	return entries
}

func probeProcessName(ctx context.Context, now time.Time, name string) []Entry {
	tctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(tctx, "pgrep", "-x", name).Output()
	if err != nil {
		return nil
	}
	var entries []Entry
	for _, pid := range strings.Fields(string(out)) {
		if len(entries) >= 3 {
			break
		}
		entries = append(entries, probePID(ctx, now, pid)...)
	}
	return entries
}

func probePID(ctx context.Context, now time.Time, pid string) []Entry {
	tctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(tctx, "ps", "-p", pid, "-o", "lstart=,comm=").Output()
	if err != nil {
		return nil
	}
	line := strings.TrimSpace(string(out))
	if line == "" {
		return nil
	}
	// lstart is 5 space-separated fields: "Sat Dec  5 09:12:04 2026"
	fields := strings.Fields(line)
	if len(fields) < 6 {
		return nil
	}
	startStr := strings.Join(fields[:5], " ")
	comm := strings.Join(fields[5:], " ")
	t, err := time.ParseInLocation("Mon Jan 2 15:04:05 2006", startStr, now.Location())
	if err != nil {
		return []Entry{{
			Tag:    "proc",
			Label:  "pid " + pid,
			Detail: fmt.Sprintf("started %s  (%s)", startStr, comm),
		}}
	}
	return []Entry{{
		Tag:      "proc",
		Label:    "started",
		Time:     &t,
		Relative: FormatRelative(now, t),
		Detail:   fmt.Sprintf("pid %s (%s)", pid, comm),
	}}
}

// --- 6. LaunchAgent / LaunchDaemon Schedule Probe ---

var (
	reStartInterval = regexp.MustCompile(`<key>StartInterval</key>\s*<integer>(\d+)</integer>`)
	reCalHour       = regexp.MustCompile(`<key>Hour</key>\s*<integer>(\d+)</integer>`)
	reCalMinute     = regexp.MustCompile(`<key>Minute</key>\s*<integer>(\d+)</integer>`)
	reCalWeekday    = regexp.MustCompile(`<key>Weekday</key>\s*<integer>(\d+)</integer>`)
)

func probeLaunchd(now time.Time, target string) []Entry {
	home, _ := os.UserHomeDir()
	dirs := []string{
		filepath.Join(home, "Library", "LaunchAgents"),
		"/Library/LaunchAgents",
		"/Library/LaunchDaemons",
	}
	needle := strings.ToLower(target)
	var entries []Entry
	for _, dir := range dirs {
		files, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, f := range files {
			name := f.Name()
			if !strings.HasSuffix(name, ".plist") || !strings.Contains(strings.ToLower(name), needle) {
				continue
			}
			full := filepath.Join(dir, name)
			data, err := os.ReadFile(full)
			if err != nil {
				continue
			}
			text := string(data)
			sched := describeLaunchdSchedule(text)
			info, _ := f.Info()
			var ts *time.Time
			rel := ""
			if info != nil {
				m := info.ModTime()
				ts = &m
				rel = FormatRelative(now, m)
			}
			entries = append(entries, Entry{
				Tag:      "launchd",
				Label:    strings.TrimSuffix(name, ".plist"),
				Time:     ts,
				Relative: rel,
				Detail:   fmt.Sprintf("%s  (%s)", sched, full),
			})
			if len(entries) >= 5 {
				return entries
			}
		}
	}
	return entries
}

func describeLaunchdSchedule(plistXML string) string {
	if m := reStartInterval.FindStringSubmatch(plistXML); len(m) == 2 {
		if sec, err := strconv.Atoi(m[1]); err == nil {
			return fmt.Sprintf("every %s", (time.Duration(sec) * time.Second).String())
		}
	}
	if strings.Contains(plistXML, "<key>StartCalendarInterval</key>") {
		var parts []string
		if m := reCalWeekday.FindStringSubmatch(plistXML); len(m) == 2 {
			parts = append(parts, "weekday="+m[1])
		}
		if m := reCalHour.FindStringSubmatch(plistXML); len(m) == 2 {
			h := m[1]
			min := "00"
			if mm := reCalMinute.FindStringSubmatch(plistXML); len(mm) == 2 {
				min = fmt.Sprintf("%02s", mm[1])
			}
			parts = append(parts, fmt.Sprintf("at %s:%s", h, min))
		}
		if len(parts) > 0 {
			return "calendar " + strings.Join(parts, " ")
		}
		return "calendar schedule"
	}
	if strings.Contains(plistXML, "<key>KeepAlive</key>") {
		return "KeepAlive daemon"
	}
	if strings.Contains(plistXML, "<key>RunAtLoad</key>") {
		return "RunAtLoad"
	}
	return "plist present"
}

// --- 7. macOS Spotlight App Probe ---

func probeMacApp(ctx context.Context, now time.Time, target string) []Entry {
	appPath := target
	if !strings.HasSuffix(strings.ToLower(appPath), ".app") {
		appPath = filepath.Join("/Applications", target+".app")
	}
	if _, err := os.Stat(appPath); err != nil {
		// Try case-insensitive match in /Applications
		entries, rErr := os.ReadDir("/Applications")
		if rErr != nil {
			return nil
		}
		want := strings.ToLower(target) + ".app"
		found := ""
		for _, e := range entries {
			if strings.ToLower(e.Name()) == want {
				found = filepath.Join("/Applications", e.Name())
				break
			}
		}
		if found == "" {
			return nil
		}
		appPath = found
	}

	tctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(tctx, "mdls", "-name", "kMDItemLastUsedDate", "-name", "kMDItemDateAdded", appPath).Output()
	if err != nil {
		return nil
	}

	var result []Entry
	for _, line := range strings.Split(string(out), "\n") {
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			continue
		}
		k := strings.TrimSpace(line[:eq])
		v := strings.TrimSpace(line[eq+1:])
		if v == "" || v == "(null)" {
			continue
		}
		t, err := time.Parse("2006-01-02 15:04:05 -0700", v)
		if err != nil {
			continue
		}
		local := t.In(now.Location())
		label := "added"
		if k == "kMDItemLastUsedDate" {
			label = "last opened"
		}
		result = append(result, Entry{
			Tag:      "app",
			Label:    label,
			Time:     &local,
			Relative: FormatRelative(now, local),
			Detail:   filepath.Base(appPath),
		})
	}
	return result
}

// --- 8. System Events (Boot, Wake/Sleep, Backup) ---

var reBootSec = regexp.MustCompile(`sec\s*=\s*(\d+)`)

func probeBoot(ctx context.Context, now time.Time) []Entry {
	tctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	if runtime.GOOS == "darwin" {
		out, err := exec.CommandContext(tctx, "sysctl", "-n", "kern.boottime").Output()
		if err == nil {
			if m := reBootSec.FindStringSubmatch(string(out)); len(m) == 2 {
				if sec, err := strconv.ParseInt(m[1], 10, 64); err == nil {
					t := time.Unix(sec, 0).In(now.Location())
					detail := bootSystemDetails(tctx)
					if detail == "" {
						detail = fmt.Sprintf("%s/%s", runtime.GOOS, runtime.GOARCH)
					}
					return []Entry{{
						Tag:      "system",
						Label:    "last boot",
						Time:     &t,
						Relative: FormatRelative(now, t),
						Detail:   detail,
					}}
				}
			}
		}
	}
	if out, err := exec.CommandContext(tctx, "uptime").Output(); err == nil {
		return []Entry{{
			Tag:    "system",
			Label:  "uptime",
			Detail: strings.TrimSpace(string(out)),
		}}
	}
	return nil
}

func bootSystemDetails(ctx context.Context) string {
	var parts []string
	verOut, err1 := exec.CommandContext(ctx, "sw_vers", "-productVersion").Output()
	buildOut, err2 := exec.CommandContext(ctx, "sw_vers", "-buildVersion").Output()
	if err1 == nil {
		ver := strings.TrimSpace(string(verOut))
		if err2 == nil {
			parts = append(parts, fmt.Sprintf("macOS %s (%s) %s", ver, strings.TrimSpace(string(buildOut)), runtime.GOARCH))
		} else {
			parts = append(parts, fmt.Sprintf("macOS %s %s", ver, runtime.GOARCH))
		}
	}
	if loadOut, err := exec.CommandContext(ctx, "sysctl", "-n", "vm.loadavg").Output(); err == nil {
		fields := strings.Fields(strings.Trim(strings.TrimSpace(string(loadOut)), "{}"))
		if len(fields) >= 3 {
			parts = append(parts, fmt.Sprintf("load %s, %s, %s", fields[0], fields[1], fields[2]))
		}
	}
	return strings.Join(parts, " · ")
}

var (
	rePmsetSleepReason = regexp.MustCompile(`due to '([^']+)'`)
	rePmsetWakeDue     = regexp.MustCompile(`due to\s+(.+?)\s+Using\s+`)
	rePmsetPower       = regexp.MustCompile(`Using\s+(AC|BATT|Batt)\s*\(Charge:(\d+%)\)`)
	rePmsetSecs        = regexp.MustCompile(`\b(\d+)\s+secs\b`)
)

func probeWakeSleep(ctx context.Context, now time.Time, mode string) []Entry {
	if runtime.GOOS != "darwin" {
		return nil
	}
	tctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(tctx, "pmset", "-g", "log").Output()
	if err != nil {
		return nil
	}
	lines := strings.Split(string(out), "\n")
	var matches []Entry
	for i := len(lines) - 1; i >= 0 && len(matches) < 5; i-- {
		line := lines[i]
		if mode == "sleep" {
			if !strings.Contains(line, "Entering Sleep") {
				continue
			}
		} else {
			if !(strings.Contains(line, "Wake from") || strings.Contains(line, "FullWake")) {
				continue
			}
			if strings.Contains(line, "DarkWake ") && !strings.Contains(line, "FullWake") {
				continue
			}
		}
		if len(line) < 25 {
			continue
		}
		t, err := time.Parse("2006-01-02 15:04:05 -0700", line[:25])
		if err != nil {
			continue
		}
		local := t.In(now.Location())
		matches = append(matches, Entry{
			Tag:      "system",
			Label:    mode,
			Time:     &local,
			Relative: FormatRelative(now, local),
			Detail:   formatPmsetDetail(mode, strings.TrimSpace(line[25:])),
		})
	}
	return matches
}

func formatPmsetDetail(mode, raw string) string {
	var parts []string

	if mode == "sleep" {
		if m := rePmsetSleepReason.FindStringSubmatch(raw); len(m) == 2 {
			parts = append(parts, m[1])
		} else {
			parts = append(parts, "Sleep")
		}
	} else {
		reason := ""
		if m := rePmsetWakeDue.FindStringSubmatch(raw); len(m) == 2 {
			r := strings.TrimSpace(m[1])
			// Strip noisy low-level SMC hex tokens while keeping human triggers like lid / HID Activity / UserActivity
			if slash := strings.LastIndexByte(r, '/'); slash >= 0 && slash+1 < len(r) {
				tail := strings.TrimSpace(r[slash+1:])
				if strings.Contains(strings.ToLower(r[:slash]), "lid") {
					r = "lid / " + tail
				} else {
					r = tail
				}
			}
			reason = r
		}
		kind := "Wake"
		if strings.Contains(raw, "FullWake") {
			kind = "Full wake"
		} else if strings.Contains(raw, "Deep Idle") {
			kind = "Wake from Deep Idle"
		}
		if reason != "" {
			parts = append(parts, fmt.Sprintf("%s (%s)", kind, reason))
		} else {
			parts = append(parts, kind)
		}
	}

	if m := rePmsetPower.FindStringSubmatch(raw); len(m) == 3 {
		src := "AC"
		if strings.EqualFold(m[1], "batt") {
			src = "Battery"
		}
		parts = append(parts, fmt.Sprintf("%s %s", src, m[2]))
	}

	if mode == "sleep" {
		if m := rePmsetSecs.FindStringSubmatch(raw); len(m) == 2 {
			if sec, err := strconv.Atoi(m[1]); err == nil && sec > 0 {
				d := time.Duration(sec) * time.Second
				parts = append(parts, "slept "+formatShortDuration(d))
			}
		}
	}

	return strings.Join(parts, " · ")
}

func formatShortDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		m := int(d.Minutes())
		s := int(d.Seconds()) % 60
		if s > 0 {
			return fmt.Sprintf("%dm %ds", m, s)
		}
		return fmt.Sprintf("%dm", m)
	}
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	if m > 0 {
		return fmt.Sprintf("%dh %dm", h, m)
	}
	return fmt.Sprintf("%dh", h)
}

func probeBackup(ctx context.Context, now time.Time) []Entry {
	if runtime.GOOS != "darwin" {
		return nil
	}
	tctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(tctx, "tmutil", "latestbackup").Output()
	if err != nil {
		return []Entry{{
			Tag:    "backup",
			Label:  "Time Machine",
			Detail: "no local Time Machine backup found",
		}}
	}
	path := strings.TrimSpace(string(out))
	base := filepath.Base(path)
	// Format: YYYY-MM-DD-HHMMSS.backup or YYYY-MM-DD-HHMMSS
	base = strings.TrimSuffix(base, ".backup")
	base = strings.TrimSuffix(base, ".previous")
	if t, err := time.ParseInLocation("2006-01-02-150405", base, now.Location()); err == nil {
		return []Entry{{
			Tag:      "backup",
			Label:    "Time Machine",
			Time:     &t,
			Relative: FormatRelative(now, t),
			Detail:   path,
		}}
	}
	return []Entry{{
		Tag:    "backup",
		Label:  "Time Machine",
		Detail: path,
	}}
}

// --- 9. Timeline Since Helpers ---

func probeGitSince(ctx context.Context, now, cutoff time.Time, cwd string) []Entry {
	tctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	sinceArg := fmt.Sprintf("--since=%d", cutoff.Unix())
	cmd := exec.CommandContext(tctx, "git", "-C", cwd, "log", "-n", "15", sinceArg, "--format=%ct|%an|%s")
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	var entries []Entry
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		if e, ok := parseGitLogLine(now, "commit", line); ok {
			entries = append(entries, e)
		}
	}
	return entries
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max-3] + "..."
}

// --- 10. Crontab Jobs Probe ---

func readCrontab(ctx context.Context) string {
	tctx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(tctx, "crontab", "-l").Output()
	if err != nil {
		return ""
	}
	return string(out)
}

func probeAllScheduledJobs(ctx context.Context, now time.Time) []Entry {
	raw := readCrontab(ctx)
	jobs := parseCrontab(now, raw)
	sort.Slice(jobs, func(i, j int) bool {
		return jobs[i].NextRun.Before(jobs[j].NextRun)
	})
	entries := make([]Entry, 0, len(jobs))
	for _, j := range jobs {
		ts := j.NextRun
		entries = append(entries, Entry{
			Tag:      "cron",
			Label:    j.Schedule,
			Time:     &ts,
			Relative: FormatRelative(now, ts),
			Detail:   j.Command,
		})
	}
	return entries
}

func probeCrontabMatch(ctx context.Context, now time.Time, target string) []Entry {
	needle := strings.ToLower(strings.TrimSpace(target))
	if needle == "" {
		return nil
	}
	raw := readCrontab(ctx)
	if raw == "" {
		return nil
	}
	jobs := parseCrontab(now, raw)
	sort.Slice(jobs, func(i, j int) bool {
		return jobs[i].NextRun.Before(jobs[j].NextRun)
	})
	var entries []Entry
	for _, j := range jobs {
		if strings.Contains(strings.ToLower(j.Command), needle) {
			ts := j.NextRun
			entries = append(entries, Entry{
				Tag:      "cron",
				Label:    j.Schedule,
				Time:     &ts,
				Relative: FormatRelative(now, ts),
				Detail:   j.Command,
			})
		}
	}
	return entries
}
