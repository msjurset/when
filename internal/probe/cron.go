package probe

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

type cronSchedule struct {
	min   [60]bool
	hour  [24]bool
	dom   [32]bool
	month [13]bool
	dow   [7]bool
	domWC bool
	dowWC bool
}

var cronPresets = map[string]string{
	"@yearly":   "0 0 1 1 *",
	"@annually": "0 0 1 1 *",
	"@monthly":  "0 0 1 * *",
	"@weekly":   "0 0 * * 0",
	"@daily":    "0 0 * * *",
	"@midnight": "0 0 * * *",
	"@hourly":   "0 * * * *",
}

var monthNames = map[string]int{
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
	"jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12,
}

var dowNames = map[string]int{
	"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6,
}

// ParseCron parses a standard 5-field cron expression or @preset.
func ParseCron(expr string) (*cronSchedule, bool) {
	s := strings.TrimSpace(expr)
	if expanded, ok := cronPresets[strings.ToLower(s)]; ok {
		s = expanded
	}
	fields := strings.Fields(s)
	if len(fields) != 5 {
		return nil, false
	}

	var c cronSchedule
	if !parseCronField(fields[0], 0, 59, nil, c.min[:]) {
		return nil, false
	}
	if !parseCronField(fields[1], 0, 23, nil, c.hour[:]) {
		return nil, false
	}
	c.domWC = fields[2] == "*"
	if !parseCronField(fields[2], 1, 31, nil, c.dom[:]) {
		return nil, false
	}
	if !parseCronField(fields[3], 1, 12, monthNames, c.month[:]) {
		return nil, false
	}
	c.dowWC = fields[4] == "*"
	if !parseCronField(fields[4], 0, 7, dowNames, c.dow[:]) {
		return nil, false
	}
	return &c, true
}

func parseCronField(field string, minVal, maxVal int, names map[string]int, out []bool) bool {
	if field == "" {
		return false
	}
	parts := strings.Split(field, ",")
	for _, part := range parts {
		step := 1
		rangePart := part
		if slash := strings.IndexByte(part, '/'); slash >= 0 {
			rangePart = part[:slash]
			s, err := strconv.Atoi(part[slash+1:])
			if err != nil || s <= 0 {
				return false
			}
			step = s
		}

		var lo, hi int
		if rangePart == "*" {
			lo, hi = minVal, maxVal
			if maxVal == 7 {
				hi = 6
			}
		} else if dash := strings.IndexByte(rangePart, '-'); dash >= 0 {
			var ok1, ok2 bool
			lo, ok1 = parseCronAtom(rangePart[:dash], names)
			hi, ok2 = parseCronAtom(rangePart[dash+1:], names)
			if !ok1 || !ok2 || lo < minVal || hi > maxVal || lo > hi {
				return false
			}
		} else {
			v, ok := parseCronAtom(rangePart, names)
			if !ok || v < minVal || v > maxVal {
				return false
			}
			lo, hi = v, v
			if strings.Contains(part, "/") {
				hi = maxVal
				if maxVal == 7 {
					hi = 6
				}
			}
		}

		for v := lo; v <= hi; v += step {
			idx := v
			if maxVal == 7 && idx == 7 {
				idx = 0
			}
			if idx >= 0 && idx < len(out) {
				out[idx] = true
			}
		}
	}
	return true
}

func parseCronAtom(s string, names map[string]int) (int, bool) {
	if names != nil {
		if v, ok := names[strings.ToLower(s)]; ok {
			return v, true
		}
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return v, true
}

// NextN computes the next n trigger times strictly after from (scanning up to 4 years).
func (c *cronSchedule) NextN(from time.Time, n int) []time.Time {
	t := from.Truncate(time.Minute).Add(time.Minute)
	limit := from.AddDate(4, 0, 0)
	var out []time.Time

	for len(out) < n && t.Before(limit) {
		if !c.month[int(t.Month())] {
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, t.Location())
			continue
		}
		domOK := c.dom[t.Day()]
		dowOK := c.dow[int(t.Weekday())]
		dayMatch := false
		if c.domWC && c.dowWC {
			dayMatch = true
		} else if c.domWC {
			dayMatch = dowOK
		} else if c.dowWC {
			dayMatch = domOK
		} else {
			dayMatch = domOK || dowOK
		}
		if !dayMatch {
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
			continue
		}
		if !c.hour[t.Hour()] {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, t.Location())
			continue
		}
		if !c.min[t.Minute()] {
			t = t.Add(time.Minute)
			continue
		}
		out = append(out, t)
		t = t.Add(time.Minute)
	}
	return out
}

func probeCron(now time.Time, target string) []Entry {
	sched, ok := ParseCron(target)
	if !ok {
		return nil
	}
	runs := sched.NextN(now, 5)
	if len(runs) == 0 {
		return nil
	}
	trimmed := strings.TrimSpace(target)
	detail := "schedule: " + trimmed
	if expanded, isPreset := cronPresets[strings.ToLower(trimmed)]; isPreset {
		detail = fmt.Sprintf("schedule: %s (%s)", trimmed, expanded)
	}
	entries := make([]Entry, 0, len(runs))
	for i, r := range runs {
		ts := r
		entries = append(entries, Entry{
			Tag:      "cron",
			Label:    fmt.Sprintf("next #%d", i+1),
			Time:     &ts,
			Relative: FormatRelative(now, ts),
			Detail:   detail,
		})
	}
	return entries
}

// crontabJob represents a single parsed active line from `crontab -l`.
type crontabJob struct {
	Schedule string
	Command  string
	NextRun  time.Time
}

// parseCrontab parses the output of `crontab -l` and computes the next run for each active job.
func parseCrontab(now time.Time, raw string) []crontabJob {
	var jobs []crontabJob
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		// Skip environment variable assignments like PATH=... or SHELL=...
		if !strings.HasPrefix(trimmed, "@") {
			if eq := strings.IndexByte(trimmed, '='); eq > 0 {
				sp := strings.IndexAny(trimmed, " \t")
				if sp < 0 || eq < sp {
					continue
				}
			}
		}

		var expr, cmd string
		if strings.HasPrefix(trimmed, "@") {
			idx := strings.IndexAny(trimmed, " \t")
			if idx < 0 {
				continue
			}
			expr = trimmed[:idx]
			cmd = strings.TrimSpace(trimmed[idx+1:])
		} else {
			// Extract first 5 whitespace-separated fields as schedule, rest as command
			fields, rest := splitFirstNFields(trimmed, 5)
			if len(fields) < 5 || rest == "" {
				continue
			}
			expr = strings.Join(fields, " ")
			cmd = rest
		}

		sched, ok := ParseCron(expr)
		if !ok {
			continue
		}
		runs := sched.NextN(now, 1)
		if len(runs) == 0 {
			continue
		}
		jobs = append(jobs, crontabJob{
			Schedule: expr,
			Command:  cmd,
			NextRun:  runs[0],
		})
	}
	return jobs
}

func splitFirstNFields(s string, n int) ([]string, string) {
	var fields []string
	i := 0
	for len(fields) < n && i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			break
		}
		start := i
		for i < len(s) && s[i] != ' ' && s[i] != '\t' {
			i++
		}
		fields = append(fields, s[start:i])
	}
	return fields, strings.TrimSpace(s[i:])
}
