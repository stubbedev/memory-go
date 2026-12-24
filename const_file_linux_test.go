package memory_test

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"

	memory "github.com/stubbedev/memory-go"
)

func TestConstFileKeepsPOSIXLocks(t *testing.T) {
	t.Parallel()

	path := writeFile(t, []byte("database"))
	db, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	closeAfter(t, db)
	if err := unix.FcntlFlock(db.Fd(), unix.F_SETLK, &unix.Flock_t{Type: unix.F_WRLCK}); err != nil {
		t.Fatal(err)
	}
	locked := func() bool {
		probe := unix.Flock_t{Type: unix.F_WRLCK}
		other, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		closeAfter(t, other)
		if err := unix.FcntlFlock(other.Fd(), unix.F_OFD_GETLK, &probe); err != nil {
			t.Fatal(err)
		}
		return probe.Type != unix.F_UNLCK
	}
	c, err := memory.OpenConstFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !locked() {
		t.Fatal("opening a ConstFile dropped the lock the process held on the file")
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if locked() {
		t.Error("the lock survived Close, so the file need not stay open; the documentation of ConstFile is out of date")
	}
}
