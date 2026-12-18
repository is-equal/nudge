//go:build unix

package fsops

import "syscall"

// readFlags make open return at once on a FIFO or a device, so the call cannot block forever.
const readFlags = syscall.O_NONBLOCK
