package player

import (
	"path/filepath"
	"testing"
)

func TestAcquireInstanceLock(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "subtui_test.lock")

	release1, primary1 := acquireInstanceLock(lockPath)
	if !primary1 {
		t.Fatal("first acquireInstanceLock() call should be primary")
	}
	defer release1()

	release2, primary2 := acquireInstanceLock(lockPath)
	if primary2 {
		release2()
		t.Fatal("second acquireInstanceLock() call while lock is held should not be primary")
	}
	release2()

	// Releasing the first lock should allow a subsequent caller to acquire primary.
	release1()
	release3, primary3 := acquireInstanceLock(lockPath)
	if !primary3 {
		t.Fatal("acquireInstanceLock() after release should be primary")
	}
	release3()
}
