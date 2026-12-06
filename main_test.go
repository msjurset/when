package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/msjurset/when/internal/probe"
)

func TestRunVersionCompletionsAndDateMath(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"-version"}, &out, &errBuf); code != 0 || !strings.Contains(out.String(), "when ") {
		t.Fatalf("-version = %d, out=%q", code, out.String())
	}

	out.Reset()
	if code := run([]string{"-completion", "zsh"}, &out, &errBuf); code != 0 || !strings.Contains(out.String(), "#compdef when") {
		t.Fatalf("-completion zsh failed: code=%d", code)
	}

	out.Reset()
	if code := run([]string{"-completion", "bash"}, &out, &errBuf); code != 0 || !strings.Contains(out.String(), "complete -F _when when") {
		t.Fatalf("-completion bash failed: code=%d", code)
	}

	out.Reset()
	if code := run([]string{"-14d"}, &out, &errBuf); code != 0 || !strings.Contains(out.String(), "SOURCE") || !strings.Contains(out.String(), "date") {
		t.Fatalf("negative date offset -14d failed: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	out.Reset()
	if code := run([]string{"-no-header", "-14d"}, &out, &errBuf); code != 0 || strings.Contains(out.String(), "SOURCE") {
		t.Fatalf("-no-header failed: code=%d out=%q", code, out.String())
	}

	out.Reset()
	if code := run([]string{"-json", "tokyo"}, &out, &errBuf); code != 0 || !strings.Contains(out.String(), "Asia/Tokyo") {
		t.Fatalf("-json tokyo failed: code=%d out=%q", code, out.String())
	}

	out.Reset()
	if code := run([]string{"-explain", "sleep"}, &out, &errBuf); code != 0 || !strings.Contains(out.String(), "pmset -g log") {
		t.Fatalf("-explain sleep failed: code=%d out=%q", code, out.String())
	}

	out.Reset()
	if code := run([]string{"-explain", "-since", "today", "-all"}, &out, &errBuf); code != 0 || strings.Contains(out.String(), "Disabled in config:") {
		t.Fatalf("-explain -since today -all failed: code=%d out=%q", code, out.String())
	}
}

func TestWrapText(t *testing.T) {
	lines := wrapText("one two three four five six", 10)
	if len(lines) < 3 {
		t.Fatalf("expected >= 3 wrapped lines, got %v", lines)
	}
	for _, l := range lines {
		if len(l) > 10 {
			t.Errorf("line %q exceeds max width 10", l)
		}
	}

	// Hard break on long path token
	hard := wrapText("/very/long/path/without/any/spaces/at/all", 12)
	if len(hard) != 4 {
		t.Fatalf("expected 4 hard-wrapped lines, got %v", hard)
	}
}

func TestRenderResultHangingIndent(t *testing.T) {
	ts := time.Date(2026, 12, 6, 8, 1, 0, 0, time.UTC)
	res := probe.Result{
		Target: "cron",
		Entries: []probe.Entry{
			{
				Tag:      "cron",
				Label:    "1 8 * * *",
				Time:     &ts,
				Relative: "in 10h",
				Detail:   "ditto /src/path/one /dst/path/two --extra-flag --another-long-option",
			},
		},
	}
	var buf bytes.Buffer
	renderResult(&buf, res, false, false, false, true, 80)
	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	if len(lines) < 3 {
		t.Fatalf("expected header + wrapped rows, got %d lines:\n%s", len(lines), buf.String())
	}
	detailsIdx := strings.Index(lines[0], "DETAILS")
	if detailsIdx <= 0 {
		t.Fatalf("missing DETAILS header in %q", lines[0])
	}
	expectedPrefix := strings.Repeat(" ", detailsIdx)
	for _, cont := range lines[2:] {
		if !strings.HasPrefix(cont, expectedPrefix) {
			t.Errorf("continuation line not aligned to DETAILS column (%d):\nheader: %q\nline:   %q", detailsIdx, lines[0], cont)
		}
		if len(cont) > 80 {
			t.Errorf("line exceeds terminal width 80 (len=%d): %q", len(cont), cont)
		}
	}
}
