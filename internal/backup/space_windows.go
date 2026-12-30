package backup

import "golang.org/x/sys/windows"

func freeBytes(dir string) (uint64, error) {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, err
	}
	var free uint64 // what this user may still use, which a quota can make less than what is free
	return free, windows.GetDiskFreeSpaceEx(p, &free, nil, nil)
}
