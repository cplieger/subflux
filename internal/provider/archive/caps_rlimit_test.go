//go:build !race

package archive

import "syscall"

// limitAddressSpace gives the process rarMemory above what it has: far below
// the gigabytes an uncapped decoder asks for, so that decoder dies on the limit
// instead of taking the host's memory.
func limitAddressSpace() error {
	size, err := addressSpace()
	if err != nil {
		return err
	}
	return syscall.Setrlimit(syscall.RLIMIT_AS, &syscall.Rlimit{Cur: size + rarMemory, Max: size + rarMemory})
}
