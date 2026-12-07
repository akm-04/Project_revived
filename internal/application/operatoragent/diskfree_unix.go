//go:build !windows

package operatoragent

import "syscall"

// DiskFree reports the bytes available to the current user at path, which the
// diagnose report shows for the agent root and the snapshot folder.
func DiskFree(path string) (uint64, error) {
	var stats syscall.Statfs_t
	if err := syscall.Statfs(path, &stats); err != nil {
		return 0, err
	}
	return uint64(stats.Bavail) * uint64(stats.Bsize), nil
}
