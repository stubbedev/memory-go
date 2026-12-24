package memory_test

import (
	"reflect"
	"testing"

	memory "github.com/stubbedev/memory-go"
)

type settableInner struct{ hidden []int }

type settableOuter struct {
	Open   int
	secret string
	settableInner
	nested struct{ deep *int }
}

func TestSettableReachesUnexportedFields(t *testing.T) {
	t.Parallel()

	n := 1
	x := settableOuter{Open: 1, secret: "s", hidden: []int{1}}
	x.nested.deep = &n
	v := reflect.ValueOf(&x).Elem()
	for _, path := range [][]int{{0}, {1}, {2, 0}, {3, 0}} {
		f := memory.Settable(v.FieldByIndex(path))
		if !f.CanSet() || !f.CanInterface() || f.IsZero() {
			t.Fatalf("field %v: CanSet %t, CanInterface %t, IsZero %t", path, f.CanSet(), f.CanInterface(), f.IsZero())
		}
		f.SetZero()
	}
	if !reflect.ValueOf(x).IsZero() {
		t.Errorf("x = %+v, want zero", x)
	}
	memory.Settable(v.Field(1)).SetString("set")
	if x.secret != "set" {
		t.Errorf("secret = %q", x.secret)
	}
}

func TestSettableNeedsAnAddress(t *testing.T) {
	t.Parallel()

	mustPanic(t, "unaddressable", func() { memory.Settable(reflect.ValueOf(settableOuter{}).Field(1)) })
}
