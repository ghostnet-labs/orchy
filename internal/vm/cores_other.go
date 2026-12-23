//go:build !darwin

package vm

// cores is only for a Mac, where VMs run. This lets the rest of orchy be built
// and tested elsewhere, as in a Linux room's VM.
func cores() int { return 4 }
