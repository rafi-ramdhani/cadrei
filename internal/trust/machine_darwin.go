package trust

import "syscall"

// systemID is the Mac's hardware id, as the kernel gives it.
func systemID() (string, error) { return syscall.Sysctl("kern.uuid") }
