package memory_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/memory-go/memtest"
)

type imagePair struct {
	A uint32
	B int16
}

func buildImage(t *testing.T, a memory.Allocator) *memory.Image {
	t.Helper()
	b, err := memory.NewImageBuilder(a, "test")
	if err != nil {
		t.Fatal(err)
	}
	ints, err := memory.MakeSection[uint64](b, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for i := range ints {
		ints[i] = uint64(i * i)
	}
	if _, err := memory.MakeSection[byte](b, 0); err != nil {
		t.Fatal(err)
	}
	pairs, err := memory.MakeSection[imagePair](b, 3)
	if err != nil {
		t.Fatal(err)
	}
	copy(pairs, []imagePair{{1, -1}, {2, -2}, {3, -3}})
	return b.Build()
}

func checkImage(t *testing.T, img *memory.Image) {
	t.Helper()
	if img.Kind() != "test" || img.Len() != 3 {
		t.Fatalf("Kind %q, Len %d", img.Kind(), img.Len())
	}
	ints, err := memory.Section[uint64](img, 0)
	if err != nil {
		t.Fatal(err)
	}
	if ints.Len() != 1000 || ints.At(999) != 999*999 {
		t.Fatalf("ints: len %d, [999] %d", ints.Len(), ints.At(999))
	}
	empty, err := memory.Section[byte](img, 1)
	if err != nil || empty.Len() != 0 {
		t.Fatalf("empty: len %d, err %v", empty.Len(), err)
	}
	pairs, err := memory.Section[imagePair](img, 2)
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Collect(pairs.Values()); !slices.Equal(got, []imagePair{{1, -1}, {2, -2}, {3, -3}}) {
		t.Fatalf("pairs = %v", got)
	}
}

func TestImageInMemoryAndFromFile(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	img := buildImage(t, a)
	checkImage(t, img)

	path := filepath.Join(t.TempDir(), "img")
	if err := img.WriteFile(path); err != nil {
		t.Fatal(err)
	}
	if err := img.Close(); err != nil {
		t.Fatal(err)
	}
	if a.Stats().Live != 0 {
		t.Fatalf("Close left %d allocations", a.Stats().Live)
	}
	mapped, err := memory.OpenImage(path, "test")
	if err != nil {
		t.Fatal(err)
	}
	checkImage(t, mapped)
	if err := mapped.Close(); err != nil {
		t.Fatal(err)
	}
	if err := mapped.Close(); err != nil {
		t.Errorf("second Close = %v", err)
	}
}

func TestImageFileIsDeterministicAndReplaced(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first"), filepath.Join(dir, "second")
	if err := os.WriteFile(second, []byte("old contents"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{first, second} {
		img := buildImage(t, a)
		if err := img.WriteFile(path); err != nil {
			t.Fatal(err)
		}
		if err := img.Close(); err != nil {
			t.Fatal(err)
		}
	}
	x, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	y, err := os.ReadFile(second)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(x, y) {
		t.Error("the same image wrote different files")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Errorf("directory holds %d files, want 2: temporary files left behind", len(entries))
	}
}

func TestImageRejectsHandles(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	b, err := memory.NewImageBuilder(a, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Free()
	if _, err := memory.MakeSection[memory.String](b, 1); !errors.Is(err, memory.ErrHoldsPointers) {
		t.Errorf("String section: err = %v, want ErrHoldsPointers", err)
	}
	if _, err := memory.MakeSection[treeNode](b, 1); !errors.Is(err, memory.ErrHoldsPointers) {
		t.Errorf("handle fields: err = %v, want ErrHoldsPointers", err)
	}
	if _, err := memory.MakeSection[uint8](b, -1); !errors.Is(err, memory.ErrNegativeLen) {
		t.Errorf("negative length: err = %v, want ErrNegativeLen", err)
	}
	if _, err := memory.NewImageBuilder(a, "a kind name that is longer than thirty-two bytes"); !errors.Is(err, memory.ErrTooLarge) {
		t.Errorf("long kind: err = %v, want ErrTooLarge", err)
	}
}

func TestImageBuilderFreeReleasesSections(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	b, err := memory.NewImageBuilder(a, "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := memory.MakeSection[uint64](b, 4096); err != nil {
		t.Fatal(err)
	}
	if err := b.Free(); err != nil {
		t.Fatal(err)
	}
	if a.Stats().Live != 0 {
		t.Errorf("Free left %d allocations", a.Stats().Live)
	}
}

func TestImageSectionMismatch(t *testing.T) {
	t.Parallel()

	img := buildImage(t, memtest.Local(t))
	defer img.Close()
	if _, err := memory.Section[uint32](img, 0); !errors.Is(err, memory.ErrImageMismatch) {
		t.Errorf("uint32 for uint64: err = %v, want ErrImageMismatch", err)
	}
	if _, err := memory.Section[struct{ A, B uint32 }](img, 0); !errors.Is(err, memory.ErrImageMismatch) {
		t.Errorf("struct for uint64: err = %v, want ErrImageMismatch", err)
	}
	if _, err := memory.Section[uint64](img, 3); !errors.Is(err, memory.ErrImageMismatch) {
		t.Errorf("section 3 of 3: err = %v, want ErrImageMismatch", err)
	}
}

func TestOpenImageRejects(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	good := filepath.Join(dir, "good")
	img := buildImage(t, memtest.Local(t))
	if err := img.WriteFile(good); err != nil {
		t.Fatal(err)
	}
	if err := img.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(good)
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, b []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	badMagic := slices.Clone(data)
	badMagic[0] = 'X'
	overrun := slices.Clone(data)
	table := binary.NativeEndian.Uint64(overrun[56:])
	binary.NativeEndian.PutUint64(overrun[table+24:], 1<<40)
	misaligned := slices.Insert(slices.Clone(data), int(table), make([]byte, 8)...)
	binary.NativeEndian.PutUint64(misaligned[56:], table+8)
	tests := []struct {
		name string
		path string
		kind string
		want error
	}{
		{name: "other kind", path: good, kind: "other", want: memory.ErrImageMismatch},
		{name: "empty", path: write("empty", nil), kind: "test", want: memory.ErrNotImageFile},
		{name: "magic", path: write("magic", badMagic), kind: "test", want: memory.ErrNotImageFile},
		{name: "truncated table", path: write("table", data[:len(data)-8]), kind: "test", want: memory.ErrNotImageFile},
		{name: "misaligned table", path: write("misaligned", misaligned), kind: "test", want: memory.ErrNotImageFile},
		{name: "section overruns", path: write("overrun", overrun), kind: "test", want: memory.ErrNotImageFile},
		{name: "missing", path: filepath.Join(dir, "missing"), kind: "test", want: os.ErrNotExist},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			img, err := memory.OpenImage(tc.path, tc.kind)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if img != nil {
				t.Errorf("img = %v on error", img)
			}
		})
	}
}
