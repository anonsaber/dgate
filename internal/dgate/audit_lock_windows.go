//go:build windows

package dgate

import (
	"os"
	"sync"
	"syscall"
	"unsafe"
)

var (
	auditLockMu    sync.Mutex
	kernel32DLL    = syscall.NewLazyDLL("kernel32.dll")
	procLockFileEx = kernel32DLL.NewProc("LockFileEx")
	procUnlockFile = kernel32DLL.NewProc("UnlockFileEx")
)

const lockfileExclusiveLock = 0x00000002

func withAuditFileLock(lockPath string, fn func()) {
	auditLockMu.Lock()
	defer auditLockMu.Unlock()

	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		fn()
		return
	}
	defer f.Close()

	var ol syscall.Overlapped
	r1, _, _ := procLockFileEx.Call(
		f.Fd(),
		uintptr(lockfileExclusiveLock),
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&ol)),
	)
	if r1 == 0 {
		fn()
		return
	}
	defer func() {
		var uol syscall.Overlapped
		_, _, _ = procUnlockFile.Call(
			f.Fd(),
			0,
			1,
			0,
			uintptr(unsafe.Pointer(&uol)),
		)
	}()
	fn()
}
