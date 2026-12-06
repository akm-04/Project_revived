// Package toolchain locates the external executables the operator agent runs:
// the P2 portable tools folder when one is set, otherwise the agent's PATH.
package toolchain

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
)

// The PostgreSQL client tools the backup service and the P2 diagnostic share.
const (
	DumpExecutable    = "pg_dump"
	RestoreExecutable = "pg_restore"
	SQLExecutable     = "psql"
	GooseExecutable   = "goose"
)

// Locate finds one executable in the tools folder, or on PATH when the folder
// is unset.
func Locate(directory, name string) (string, error) {
	if directory == "" {
		path, err := exec.LookPath(name)
		if err != nil {
			return "", errors.New(name + " is not on PATH")
		}
		return path, nil
	}
	path := filepath.Join(directory, name)
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return "", errors.New(name + " is missing from the tools folder")
	}
	return path, nil
}
