//go:build unix

package memory

import (
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

type constMapping struct {
	p    unsafe.Pointer
	size int
}

func mapReadOnly(f *os.File, size int) (constMapping, error) {
	p, err := unix.MmapPtr(int(f.Fd()), 0, nil, uintptr(size), unix.PROT_READ, unix.MAP_SHARED)
	return constMapping{p: p, size: size}, err
}

func (m constMapping) unmap() error { return unix.MunmapPtr(m.p, uintptr(m.size)) }
