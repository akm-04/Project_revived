//go:build windows

package operatoragent

import "golang.org/x/sys/windows"

// DiskFree reports the bytes available to the current user at path, which the
// diagnose report shows for the agent root and the snapshot folder.
func DiskFree(path string) (uint64, error) {
	pointer, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var available, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(pointer, &available, &total, &free); err != nil {
		return 0, err
	}
	return available, nil
}
