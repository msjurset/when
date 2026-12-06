//go:build !(darwin || linux || freebsd || openbsd || netbsd)

package main

import (
	"os"
	"strconv"
)

func terminalWidth(_ *os.File) int {
	if cols := os.Getenv("COLUMNS"); cols != "" {
		if n, err := strconv.Atoi(cols); err == nil && n > 0 {
			return n
		}
	}
	return 0
}
