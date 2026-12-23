package frozen_test

import (
	"encoding/binary"
	"errors"
	"reflect"
	"testing"

	"github.com/stubbedev/memory-go/internal/frozen"
	"github.com/stubbedev/memory-go/memtest"
)

func TestHashSeparatesNearbyInputs(t *testing.T) {
	t.Parallel()

	inputs := []struct {
		seed uint64
		in   string
	}{{0, ""}, {0, "a"}, {1, "a"}, {0, "a\x00"}, {0, "abcdefgh"}, {0, "abcdefghi"}, {0, "abcdefgh\x00"}}
	seen := map[uint64]int{}
	for i, in := range inputs {
		h := frozen.Hash(in.seed, []byte(in.in))
		if j, ok := seen[h]; ok {
			t.Errorf("Hash(%d, %q) = Hash(%d, %q)", in.seed, in.in, inputs[j].seed, inputs[j].in)
		}
		seen[h] = i
	}
}

func TestHashGolden(t *testing.T) {
	t.Parallel()

	tests := []struct {
		seed uint64
		in   string
		want uint64
	}{
		{0, "", 0xf47cdffd9671363d},
		{0, "a", 0x1a8ebf03d39e7cee},
		{7, "frozen containers", 0x614d6f03a0713ea8},
	}
	for _, tc := range tests {
		if got := frozen.Hash(tc.seed, []byte(tc.in)); got != tc.want {
			t.Errorf("Hash(%d, %q) = %#x, want %#x", tc.seed, tc.in, got, tc.want)
		}
	}
}

func TestCheckKey(t *testing.T) {
	t.Parallel()

	type packed struct {
		A uint32
		B [2]uint16
	}
	type padded struct {
		A uint8
		B uint32
	}
	type tailPadded struct {
		A uint32
		B uint8
	}
	type withFloat struct {
		A uint32
		F float32
	}
	tests := []struct {
		t    reflect.Type
		want string
	}{
		{reflect.TypeFor[uint64](), ""},
		{reflect.TypeFor[bool](), ""},
		{reflect.TypeFor[[3]int16](), ""},
		{reflect.TypeFor[packed](), ""},
		{reflect.TypeFor[float64](), "frozen: key type float64: key type is not compared by its bytes"},
		{reflect.TypeFor[padded](), "frozen: key type frozen_test.padded: padding before .B: key type is not compared by its bytes"},
		{reflect.TypeFor[tailPadded](), "frozen: key type frozen_test.tailPadded: padding at the end of frozen_test.tailPadded: key type is not compared by its bytes"},
		{reflect.TypeFor[withFloat](), "frozen: key type frozen_test.withFloat: .F is float32: key type is not compared by its bytes"},
		{reflect.TypeFor[[2]complex64](), "frozen: key type [2]complex64: [i] is complex64: key type is not compared by its bytes"},
	}
	for _, tc := range tests {
		err := frozen.CheckKey(tc.t)
		if tc.want == "" {
			if err != nil {
				t.Errorf("%s: %v", tc.t, err)
			}
			continue
		}
		if !errors.Is(err, frozen.ErrKeyLayout) || err.Error() != tc.want {
			t.Errorf("%s: err = %v, want %q", tc.t, err, tc.want)
		}
	}
}

func TestPlanBoundsBucketsAndFindsEveryKey(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	for _, n := range []int{0, 1, 2, 7, 1000, 100_000} {
		keys := make([][8]byte, n)
		for i := range keys {
			binary.LittleEndian.PutUint64(keys[i][:], uint64(i)*0x9e3779b97f4a7c15)
		}
		key := func(i int) []byte { return keys[i][:] }
		meta := make([]frozen.Meta, 1)
		offsets := make([]uint32, n+1)
		order := make([]uint32, n)
		if err := frozen.Plan(a, n, key, meta, offsets, order); err != nil {
			t.Fatalf("n = %d: %v", n, err)
		}
		placed := make([]bool, n)
		for b := range n {
			if size := offsets[b+1] - offsets[b]; size > 32 {
				t.Fatalf("n = %d: bucket %d holds %d keys", n, b, size)
			}
		}
		for _, i := range order {
			placed[i] = true
		}
		for i, ok := range placed {
			if !ok {
				t.Fatalf("n = %d: key %d not placed", n, i)
			}
		}
		if int(offsets[n]) != n {
			t.Fatalf("n = %d: last offset %d", n, offsets[n])
		}
	}
}

func TestPlanRejectsDuplicates(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	for _, copies := range []int{2, 100} {
		keys := make([][]byte, copies+3)
		for i := range keys {
			keys[i] = []byte("same")
		}
		keys[0], keys[1], keys[2] = []byte("x"), []byte("y"), []byte("z")
		n := len(keys)
		err := frozen.Plan(a, n, func(i int) []byte { return keys[i] }, make([]frozen.Meta, 1), make([]uint32, n+1), make([]uint32, n))
		if !errors.Is(err, frozen.ErrDuplicateKey) {
			t.Errorf("%d copies: err = %v, want ErrDuplicateKey", copies, err)
		}
	}
}
