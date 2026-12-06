package probe

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

var tzAliases = map[string]string{
	"utc":       "UTC",
	"gmt":       "UTC",
	"z":         "UTC",
	"est":       "America/New_York",
	"edt":       "America/New_York",
	"et":        "America/New_York",
	"ny":        "America/New_York",
	"nyc":       "America/New_York",
	"new_york":  "America/New_York",
	"cst":       "America/Chicago",
	"cdt":       "America/Chicago",
	"ct":        "America/Chicago",
	"chicago":   "America/Chicago",
	"mst":       "America/Denver",
	"mdt":       "America/Denver",
	"mt":        "America/Denver",
	"denver":    "America/Denver",
	"pst":       "America/Los_Angeles",
	"pdt":       "America/Los_Angeles",
	"pt":        "America/Los_Angeles",
	"la":        "America/Los_Angeles",
	"sf":        "America/Los_Angeles",
	"seattle":   "America/Los_Angeles",
	"london":    "Europe/London",
	"uk":        "Europe/London",
	"bst":       "Europe/London",
	"paris":     "Europe/Paris",
	"berlin":    "Europe/Berlin",
	"cet":       "Europe/Berlin",
	"amsterdam": "Europe/Amsterdam",
	"zurich":    "Europe/Zurich",
	"dublin":    "Europe/Dublin",
	"dubai":     "Asia/Dubai",
	"india":     "Asia/Kolkata",
	"ist":       "Asia/Kolkata",
	"singapore": "Asia/Singapore",
	"sgt":       "Asia/Singapore",
	"hongkong":  "Asia/Hong_Kong",
	"shanghai":  "Asia/Shanghai",
	"beijing":   "Asia/Shanghai",
	"tokyo":     "Asia/Tokyo",
	"jst":       "Asia/Tokyo",
	"seoul":     "Asia/Seoul",
	"sydney":    "Australia/Sydney",
	"melbourne": "Australia/Melbourne",
	"auckland":  "Pacific/Auckland",
	"hawaii":    "Pacific/Honolulu",
	"hst":       "Pacific/Honolulu",
}

// probeTimestamp parses Unix epochs (10-digit sec / 13-digit ms) and ISO-8601/RFC3339 strings.
func probeTimestamp(now time.Time, target string) []Entry {
	s := strings.TrimSpace(target)
	if s == "" {
		return nil
	}

	// Unix epoch: 9-10 digits (seconds) or 13 digits (milliseconds)
	if isAllDigits(s) {
		if len(s) == 10 || len(s) == 9 {
			sec, err := strconv.ParseInt(s, 10, 64)
			if err == nil && sec > 100_000_000 {
				t := time.Unix(sec, 0)
				return formatTimestampEntries(now, t, "epoch (seconds)")
			}
		} else if len(s) == 13 {
			ms, err := strconv.ParseInt(s, 10, 64)
			if err == nil && ms > 100_000_000_000 {
				t := time.UnixMilli(ms)
				return formatTimestampEntries(now, t, "epoch (milliseconds)")
			}
		}
	}

	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05 MST",
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
		"2006-01-02",
		time.RFC1123Z,
		time.RFC1123,
	}
	for _, layout := range layouts {
		var t time.Time
		var err error
		if strings.Contains(layout, "Z") || strings.Contains(layout, "MST") {
			t, err = time.Parse(layout, s)
		} else {
			t, err = time.ParseInLocation(layout, s, now.Location())
		}
		if err == nil {
			return formatTimestampEntries(now, t, "parsed timestamp")
		}
	}
	return nil
}

func formatTimestampEntries(now, t time.Time, kind string) []Entry {
	local := t.In(now.Location())
	utc := t.UTC()
	return []Entry{
		{
			Tag:      "time",
			Label:    "local",
			Time:     &local,
			Relative: FormatRelative(now, local),
			Detail:   fmt.Sprintf("%s (%s)", local.Format("Mon 2006-01-02 15:04:05 MST"), kind),
		},
		{
			Tag:    "time",
			Label:  "utc",
			Time:   &utc,
			Detail: fmt.Sprintf("%s  (epoch %d)", utc.Format(time.RFC3339), t.Unix()),
		},
	}
}

// probeDateMath handles relative offsets like +90d, -14d, +6h, -3w, +2y, +3mo.
func probeDateMath(now time.Time, target string) []Entry {
	s := strings.ToLower(strings.TrimSpace(target))
	if len(s) < 3 || (s[0] != '+' && s[0] != '-') {
		return nil
	}
	sign := 1
	if s[0] == '-' {
		sign = -1
	}
	rest := s[1:]

	var result time.Time
	switch {
	case strings.HasSuffix(rest, "mo"):
		n, err := strconv.Atoi(strings.TrimSuffix(rest, "mo"))
		if err != nil {
			return nil
		}
		result = now.AddDate(0, sign*n, 0)
	case strings.HasSuffix(rest, "y"):
		n, err := strconv.Atoi(strings.TrimSuffix(rest, "y"))
		if err != nil {
			return nil
		}
		result = now.AddDate(sign*n, 0, 0)
	case strings.HasSuffix(rest, "w"):
		n, err := strconv.Atoi(strings.TrimSuffix(rest, "w"))
		if err != nil {
			return nil
		}
		result = now.AddDate(0, 0, sign*n*7)
	case strings.HasSuffix(rest, "d"):
		n, err := strconv.Atoi(strings.TrimSuffix(rest, "d"))
		if err != nil {
			return nil
		}
		result = now.AddDate(0, 0, sign*n)
	default:
		d, err := time.ParseDuration(rest)
		if err != nil {
			return nil
		}
		result = now.Add(time.Duration(sign) * d)
	}

	utc := result.UTC()
	return []Entry{
		{
			Tag:      "date",
			Label:    target,
			Time:     &result,
			Relative: FormatRelative(now, result),
			Detail:   result.Format("Mon 2006-01-02 15:04:05 MST"),
		},
		{
			Tag:    "date",
			Label:  "utc",
			Time:   &utc,
			Detail: fmt.Sprintf("%s  (epoch %d)", utc.Format(time.RFC3339), result.Unix()),
		},
	}
}

// probeTimezone converts current time to a named city/abbreviation or IANA timezone.
func probeTimezone(now time.Time, target string) []Entry {
	key := strings.ToLower(strings.TrimSpace(target))
	iana, ok := tzAliases[key]
	if !ok {
		if strings.Contains(target, "/") {
			iana = target
		} else {
			return nil
		}
	}
	loc, err := time.LoadLocation(iana)
	if err != nil {
		return nil
	}
	t := now.In(loc)
	_, localOff := now.Zone()
	_, targetOff := t.Zone()
	diffHours := float64(targetOff-localOff) / 3600.0
	diffStr := fmt.Sprintf("%+.1fh vs local", diffHours)
	if diffHours == float64(int(diffHours)) {
		diffStr = fmt.Sprintf("%+dh vs local", int(diffHours))
	}
	if diffHours == 0 {
		diffStr = "same as local"
	}
	return []Entry{
		{
			Tag:    "tz",
			Label:  iana,
			Time:   &t,
			Detail: fmt.Sprintf("%s  (%s)", t.Format("Mon 2006-01-02 15:04:05 MST"), diffStr),
		},
	}
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
