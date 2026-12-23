package vm

import "syscall"

// cores is how many processors a VM gets: as many as this Mac has fast ones.
// They are shared, not set aside, so a VM that has nothing to do costs nothing.
func cores() int {
	if n, err := syscall.SysctlUint32("hw.perflevel0.logicalcpu"); err == nil && n > 4 {
		return int(n)
	}
	return 4
}
