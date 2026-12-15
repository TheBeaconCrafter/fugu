//go:build pprof

package main

// Profiling builds only: go build -tags pprof ./cmd serves net/http/pprof on FUGU_PPROF_ADDR
// (default 127.0.0.1:6060). Normal builds do not contain this file. See docs/performance.md.

import (
	"net/http"
	_ "net/http/pprof"
	"os"
)

func init() {
	addr := os.Getenv("FUGU_PPROF_ADDR")
	if addr == "" {
		addr = "127.0.0.1:6060"
	}
	go func() {
		_ = http.ListenAndServe(addr, nil)
	}()
}
