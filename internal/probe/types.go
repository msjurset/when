package probe

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/msjurset/when/internal/config"
)

// Entry represents a single timestamped or scheduled fact returned by a probe.
type Entry struct {
	Tag      string     `json:"tag"`
	Label    string     `json:"label,omitempty"`
	Time     *time.Time `json:"time,omitempty"`
	Relative string     `json:"relative,omitempty"`
	Detail   string     `json:"detail"`
}

// Result aggregates all probe outputs for a single target or timeline query.
type Result struct {
	Target    string  `json:"target"`
	Entries   []Entry `json:"entries,omitempty"`
	ElapsedMs float64 `json:"elapsed_ms"`
}

// Options controls probe behavior.
type Options struct {
	All         bool
	Since       string
	Sources     *config.SinceSources
	MaxPerSrc   int
	HistoryFile string
	CellarDirs  []string
	CWD         string
	Now         time.Time
}

// FormatRelative returns a crisp human-readable relative delta like "3h 12m ago" or "in 14d".
func FormatRelative(now, t time.Time) string {
	diff := now.Sub(t)
	future := diff < 0
	if future {
		diff = -diff
	}

	var span string
	switch {
	case diff < 10*time.Second:
		return "just now"
	case diff < time.Minute:
		span = fmt.Sprintf("%ds", int(diff.Seconds()))
	case diff < time.Hour:
		m := int(diff.Minutes())
		s := int(diff.Seconds()) % 60
		if m < 5 && s > 0 {
			span = fmt.Sprintf("%dm %ds", m, s)
		} else {
			span = fmt.Sprintf("%dm", m)
		}
	case diff < 24*time.Hour:
		h := int(diff.Hours())
		m := int(diff.Minutes()) % 60
		if m > 0 {
			span = fmt.Sprintf("%dh %dm", h, m)
		} else {
			span = fmt.Sprintf("%dh", h)
		}
	case diff < 30*24*time.Hour:
		d := int(diff.Hours()) / 24
		h := int(diff.Hours()) % 24
		if d < 7 && h > 0 {
			span = fmt.Sprintf("%dd %dh", d, h)
		} else {
			span = fmt.Sprintf("%dd", d)
		}
	case diff < 365*24*time.Hour:
		months := int(math.Round(diff.Hours() / (24 * 30.44)))
		if months < 1 {
			months = 1
		}
		span = fmt.Sprintf("%dmo", months)
	default:
		years := int(diff.Hours() / (24 * 365.25))
		remDays := int(diff.Hours()/24) - int(float64(years)*365.25)
		months := remDays / 30
		if months > 0 {
			span = fmt.Sprintf("%dy %dmo", years, months)
		} else {
			span = fmt.Sprintf("%dy", years)
		}
	}

	if future {
		return "in " + span
	}
	return span + " ago"
}

// ParseSince converts a window spec ("today", "yesterday", "2h", "30m", "7d", "2w", "YYYY-MM-DD")
// into a cutoff time relative to now.
func ParseSince(now time.Time, spec string) (time.Time, error) {
	s := strings.ToLower(strings.TrimSpace(spec))
	if s == "" {
		return time.Time{}, fmt.Errorf("empty since value")
	}

	startOfToday := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch s {
	case "today":
		return startOfToday, nil
	case "yesterday":
		return startOfToday.AddDate(0, 0, -1), nil
	case "week", "this-week":
		return startOfToday.AddDate(0, 0, -7), nil
	case "month", "this-month":
		return startOfToday.AddDate(0, -1, 0), nil
	}

	// ISO date YYYY-MM-DD
	if t, err := time.ParseInLocation("2006-01-02", s, now.Location()); err == nil {
		return t, nil
	}

	// Duration with d / w / h / m / s
	if strings.HasSuffix(s, "d") {
		n, err := strconv.Atoi(strings.TrimSuffix(s, "d"))
		if err == nil && n >= 0 {
			return now.Add(-time.Duration(n) * 24 * time.Hour), nil
		}
	}
	if strings.HasSuffix(s, "w") {
		n, err := strconv.Atoi(strings.TrimSuffix(s, "w"))
		if err == nil && n >= 0 {
			return now.Add(-time.Duration(n) * 7 * 24 * time.Hour), nil
		}
	}
	if d, err := time.ParseDuration(s); err == nil && d >= 0 {
		return now.Add(-d), nil
	}

	return time.Time{}, fmt.Errorf("unrecognized time window %q (try: today, yesterday, 2h, 7d, 2w, or YYYY-MM-DD)", spec)
}
