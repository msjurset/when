package main

import (
	"bytes"
	"strings"
	"testing"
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
}
