//go:build windows

package dgate

import "sync"

var auditLockMu sync.Mutex

func withAuditFileLock(_ string, fn func()) {
	auditLockMu.Lock()
	defer auditLockMu.Unlock()
	fn()
}
