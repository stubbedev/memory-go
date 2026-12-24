package memory_test

import (
	"bufio"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"unsafe"
)

func vmFlags(t *testing.T, b []byte) []string {
	t.Helper()
	f, err := os.Open("/proc/self/smaps")
	if err != nil {
		t.Skipf("no smaps: %v", err)
	}
	defer f.Close()
	at := uint64(uintptr(unsafe.Pointer(&b[0])))
	inside := false
	for lines := bufio.NewScanner(f); lines.Scan(); {
		var from, to uint64
		if n, _ := fmt.Sscanf(lines.Text(), "%x-%x ", &from, &to); n == 2 {
			inside = from <= at && at < to
		}
		if flags, ok := strings.CutPrefix(lines.Text(), "VmFlags:"); ok && inside {
			return strings.Fields(flags)
		}
	}
	t.Skip("the kernel reports no flags for the mapping")
	return nil
}

func TestSecretPages(t *testing.T) {
	t.Parallel()

	const dontDump, locked = "dd", "lo"
	s := newSecret(t, 100)
	if flags := vmFlags(t, s.Bytes()); !slices.Contains(flags, dontDump) || slices.Contains(flags, locked) {
		t.Errorf("flags = %q, want %s and not %s", flags, dontDump, locked)
	}
	if err := s.Lock(); err != nil {
		t.Skipf("the system does not let this process lock a page: %v", err)
	}
	if flags := vmFlags(t, s.Bytes()); !slices.Contains(flags, locked) {
		t.Errorf("flags after Lock = %q, want %s", flags, locked)
	}
}
