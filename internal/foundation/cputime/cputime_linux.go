//go:build linux

// Package cputime reads the calling process's own CPU time. The combat bench
// reference reports engine CPU beside wall time; nothing here is a clock the
// server makes decisions from.
package cputime

import (
	"syscall"
	"time"
)

// Total is the process's user plus system CPU time since start.
func Total() time.Duration {
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		return 0
	}
	user := time.Duration(usage.Utime.Sec)*time.Second + time.Duration(usage.Utime.Usec)*time.Microsecond
	system := time.Duration(usage.Stime.Sec)*time.Second + time.Duration(usage.Stime.Usec)*time.Microsecond
	return user + system
}
