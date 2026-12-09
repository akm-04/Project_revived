//go:build postgres

package main

import (
	"log"
	"net"
	"net/http"
	"net/http/pprof"
	"os"
)

// GXB_PPROF_ADDR opens the Go profiler on a loopback address for latency
// work (battle START profiling, 2026-12-08). Unset, nothing listens; a
// non-loopback address is refused so the profiler never reaches a network.
func init() {
	address := os.Getenv("GXB_PPROF_ADDR")
	if address == "" {
		return
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		log.Printf("GXB_PPROF_ADDR %q refused: loopback host:port only", address)
		return
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	go func() {
		log.Printf("pprof listening on %s: %v", address, http.ListenAndServe(address, mux))
	}()
}
