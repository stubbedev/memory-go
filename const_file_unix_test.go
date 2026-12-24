//go:build unix

package memory_test

import (
	"os"
	"testing"
)

func TestConstFileShrunkUnderneathFaults(t *testing.T) {
	t.Parallel()

	page := os.Getpagesize()
	path := writeFile(t, make([]byte, 3*page))
	b := openConstFile(t, path).Bytes()
	if err := os.Truncate(path, 1); err != nil {
		t.Fatal(err)
	}
	var sink byte
	if faults(t, func() { sink += b[page-1] }) {
		t.Error("reading the page that still holds the end of the file faulted")
	}
	if !faults(t, func() { sink += b[2*page] }) {
		t.Error("reading a page past the new end did not fault")
	}
}
