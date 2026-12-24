package memory_test

import (
	"reflect"
	"strings"
	"testing"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/memory-go/memtest"
)

func TestHandlesAreEqualOnlyIfTheyAreTheSameMemory(t *testing.T) {
	t.Parallel()

	const text = "same text"
	a := memtest.Local(t)
	slice := func() memory.Slice[byte] {
		s, err := memory.SliceFrom(a, []byte(text))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := memory.FreeSlice(a, s); err != nil {
				t.Error(err)
			}
		})
		return s
	}
	first, second := slice(), slice()
	one, copied := strings.Clone(text), strings.Clone(text)
	ptr, otherPtr := newFrom(t, a, 7), newFrom(t, a, 7)
	var pins memory.Pins
	t.Cleanup(pins.UnpinAll)
	tests := []struct {
		name           string
		x, same, other any
	}{
		{name: "StringIdentity", x: memory.IdentityOf(one), same: memory.IdentityOf(one), other: memory.IdentityOf(copied)},
		{name: "Slice", x: first, same: first, other: second},
		{name: "View", x: first.View(0, 4), same: first.View(0, 4), other: second.View(0, 4)},
		{name: "Ptr", x: ptr, same: ptr, other: otherPtr},
		{name: "Ref", x: ptr.Ref(), same: ptr.Ref(), other: otherPtr.Ref()},
		{name: "ConstRef", x: first.Const().Ref(1), same: first.Const().Ref(1), other: second.Const().Ref(1)},
		{name: "Pinned", x: memory.Pin(&pins, &one), same: memory.Pin(&pins, &one), other: memory.Pin(&pins, &copied)},
		{name: "ConstView", x: first.Const(), same: first.Const(), other: second.Const()},
	}
	for _, tc := range tests {
		if tc.x != tc.same || !reflect.DeepEqual(tc.x, tc.same) {
			t.Errorf("%s: a handle is not equal to itself", tc.name)
		}
		if tc.x == tc.other || reflect.DeepEqual(tc.x, tc.other) {
			t.Errorf("%s: handles to two copies of %q are equal: == %t, DeepEqual %t", tc.name, text, tc.x == tc.other, reflect.DeepEqual(tc.x, tc.other))
		}
	}
}

func newFrom(t *testing.T, a memory.Allocator, value int) memory.Ptr[int] {
	t.Helper()
	p, err := memory.NewFrom(a, value)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := memory.Free(a, p); err != nil {
			t.Error(err)
		}
	})
	return p
}
