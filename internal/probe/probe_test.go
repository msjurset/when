package probe

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFormatRelative(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		t    time.Time
		want string
	}{
		{now.Add(-5 * time.Second), "just now"},
		{now.Add(-45 * time.Second), "45s ago"},
		{now.Add(-3 * time.Minute), "3m ago"},
		{now.Add(-2*time.Hour - 15*time.Minute), "2h 15m ago"},
		{now.Add(-3 * 24 * time.Hour), "3d ago"},
		{now.Add(48 * time.Hour), "in 2d"},
	}
	for _, tc := range tests {
		if got := FormatRelative(now, tc.t); got != tc.want {
			t.Errorf("FormatRelative(%v) = %q, want %q", tc.t, got, tc.want)
		}
	}
}

func TestParseSince(t *testing.T) {
	now := time.Date(2026, 12, 5, 15, 30, 0, 0, time.UTC)
	got, err := ParseSince(now, "today")
	if err != nil || got.Hour() != 0 || got.Day() != 5 {
		t.Fatalf("ParseSince(today) = %v, %v", got, err)
	}
	got, err = ParseSince(now, "2h")
	if err != nil || !got.Equal(now.Add(-2*time.Hour)) {
		t.Fatalf("ParseSince(2h) = %v, %v", got, err)
	}
	got, err = ParseSince(now, "7d")
	if err != nil || !got.Equal(now.Add(-7*24*time.Hour)) {
		t.Fatalf("ParseSince(7d) = %v, %v", got, err)
	}
	if _, err := ParseSince(now, "not-a-window"); err == nil {
		t.Error("expected error for invalid window")
	}
}

func TestCronNextN(t *testing.T) {
	sched, ok := ParseCron("0 9 * * 1-5")
	if !ok {
		t.Fatal("ParseCron failed for valid weekday schedule")
	}
	// Saturday 2026-12-05 10:00 UTC -> next run should be Monday 2026-12-07 09:00 UTC
	from := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	runs := sched.NextN(from, 3)
	if len(runs) != 3 {
		t.Fatalf("got %d runs, want 3", len(runs))
	}
	wantFirst := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	if !runs[0].Equal(wantFirst) {
		t.Errorf("first run = %v, want %v", runs[0], wantFirst)
	}
}

func TestTimestampDateMathAndTimezone(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	ts := probeTimestamp(now, "1795099839")
	if len(ts) != 2 || ts[0].Tag != "time" {
		t.Fatalf("unexpected epoch entries: %+v", ts)
	}

	dm := probeDateMath(now, "+10d")
	if len(dm) != 2 || dm[0].Time == nil || dm[0].Time.Day() != 15 {
		t.Fatalf("unexpected date math entries: %+v", dm)
	}

	tz := probeTimezone(now, "tokyo")
	if len(tz) != 1 || tz[0].Label != "Asia/Tokyo" {
		t.Fatalf("unexpected tz entries: %+v", tz)
	}
}

func TestHistoryAndBrewProbes(t *testing.T) {
	tmp := t.TempDir()
	now := time.Date(2026, 12, 5, 20, 0, 0, 0, time.UTC)

	histPath := filepath.Join(tmp, "zsh_history")
	histContent := strings.Join([]string{
		": 1796400000:0;docker ps",
		": 1796450000:0;git status",
		": 1796490000:0;docker compose up",
	}, "\n") + "\n"
	if err := os.WriteFile(histPath, []byte(histContent), 0o600); err != nil {
		t.Fatal(err)
	}

	histEntries := probeHistory(now, "docker", histPath)
	if len(histEntries) != 2 || !strings.Contains(histEntries[0].Label, "2 runs") {
		t.Fatalf("unexpected history entries: %+v", histEntries)
	}

	cellar := filepath.Join(tmp, "Cellar")
	recDir := filepath.Join(cellar, "demo", "1.2.3")
	if err := os.MkdirAll(recDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(recDir, "INSTALL_RECEIPT.json"), []byte(`{"time": 1796495000}`), 0o644); err != nil {
		t.Fatal(err)
	}

	brewEntries := probeBrewFormula(now, "demo", []string{cellar})
	if len(brewEntries) != 1 || brewEntries[0].Label != "installed" || !strings.Contains(brewEntries[0].Detail, "demo 1.2.3") {
		t.Fatalf("unexpected brew entries: %+v", brewEntries)
	}

	res, err := RunSince(context.Background(), "today", Options{
		Now:        now,
		CWD:        tmp,
		CellarDirs: []string{cellar},
	})
	if err != nil {
		t.Fatalf("RunSince failed: %v", err)
	}
	foundBrew := false
	for _, e := range res.Entries {
		if e.Tag == "brew" && e.Detail == "demo 1.2.3" {
			foundBrew = true
		}
	}
	if !foundBrew {
		t.Errorf("expected demo 1.2.3 in RunSince results: %+v", res.Entries)
	}
}

func TestDomainHelpers(t *testing.T) {
	if !looksLikeDomain("github.com", "") {
		t.Error("expected github.com to look like a domain")
	}
	if looksLikeDomain("README.md", "") {
		t.Error("expected README.md not to look like a domain")
	}
	if got := registrableDomain("www.github.com"); got != "github.com" {
		t.Errorf("registrableDomain(www.github.com) = %q, want github.com", got)
	}
	if got := registrableDomain("sub.example.co.uk"); got != "example.co.uk" {
		t.Errorf("registrableDomain(sub.example.co.uk) = %q, want example.co.uk", got)
	}
}

func TestParseCrontab(t *testing.T) {
	now := time.Date(2026, 12, 5, 21, 0, 0, 0, time.UTC)
	raw := `
# comment line
SHELL=/bin/zsh
1 8 * * *	/usr/bin/backup-tool /src /dst
@monthly /usr/local/bin/monthly-report
`
	jobs := parseCrontab(now, raw)
	if len(jobs) != 2 {
		t.Fatalf("got %d jobs, want 2", len(jobs))
	}
	if jobs[0].Schedule != "1 8 * * *" || jobs[0].Command != "/usr/bin/backup-tool /src /dst" {
		t.Errorf("unexpected job[0]: %+v", jobs[0])
	}
	if jobs[1].Schedule != "@monthly" || jobs[1].Command != "/usr/local/bin/monthly-report" {
		t.Errorf("unexpected job[1]: %+v", jobs[1])
	}
}

func TestFormatPmsetDetail(t *testing.T) {
	sleepRaw := "Sleep               \tEntering Sleep state due to 'Clamshell Sleep':TCPKeepAlive=active Using Batt (Charge:92%) 1514 secs"
	gotSleep := formatPmsetDetail("sleep", sleepRaw)
	wantSleep := "Clamshell Sleep · Battery 92% · slept 25m 14s"
	if gotSleep != wantSleep {
		t.Errorf("sleep detail = %q, want %q", gotSleep, wantSleep)
	}

	wakeRaw := "Wake                \tWake from Deep Idle [CDNVA] : due to smc.sysState.Wake(0x70070000) lid SMC.OutboxNotEmpty/HID Activity Using AC (Charge:100%)"
	gotWake := formatPmsetDetail("wake", wakeRaw)
	wantWake := "Wake from Deep Idle (lid / HID Activity) · AC 100%"
	if gotWake != wantWake {
		t.Errorf("wake detail = %q, want %q", gotWake, wantWake)
	}
}

func TestParseInstallHistoryPlist(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	cutoff := now.Add(-48 * time.Hour)
	xml := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><array>
<dict>
	<key>date</key><date>2026-12-05T15:00:00Z</date>
	<key>displayName</key><string>Demo App</string>
	<key>displayVersion</key><string>2.1.0</string>
</dict>
<dict>
	<key>date</key><date>2025-01-01T00:00:00Z</date>
	<key>displayName</key><string>Old Pkg</string>
	<key>displayVersion</key><string>1.0</string>
</dict>
</array></plist>`
	entries := parseInstallHistoryPlist(now, cutoff, xml)
	if len(entries) != 1 || entries[0].Detail != "Demo App 2.1.0" {
		t.Fatalf("unexpected install history entries: %+v", entries)
	}
}
