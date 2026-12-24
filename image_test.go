package memory_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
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
	b := newImageBuilder(t, a)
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
	b := newImageBuilder(t, a)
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
	b := newImageBuilder(t, a)
	if err := b.StreamSection(8, nil); err != nil {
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

func newImageBuilder(t testing.TB, a memory.Allocator) *memory.ImageBuilder {
	t.Helper()
	b, err := memory.NewImageBuilder(a, "test")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestStreamSectionWritesTheSameFile(t *testing.T) {
	t.Parallel()

	const v070 = "b58480488f2550f983756699b6173ec9a004f552edf60db95370efcb40415437"
	var contents [][]byte
	for i, n := range []int{0, 1, 63, 64, 65, 0, 4095, 1<<16 - 1, 1 << 16, 1<<16 + 1, 1<<20 + 7, 0} {
		c := make([]byte, n)
		for j := range c {
			c[j] = byte(j*7 + i)
		}
		contents = append(contents, c)
	}
	fill := func(t *testing.T, b *memory.ImageBuilder, c []byte) {
		t.Helper()
		section, err := memory.MakeSection[byte](b, len(c))
		if err != nil {
			t.Fatal(err)
		}
		copy(section, c)
	}
	stream := func(write func(w io.Writer, c []byte) error) func(*testing.T, *memory.ImageBuilder, []byte) {
		return func(t *testing.T, b *memory.ImageBuilder, c []byte) {
			t.Helper()
			if err := b.StreamSection(len(c), func(w io.Writer) error { return write(w, c) }); err != nil {
				t.Fatal(err)
			}
		}
	}
	whole := stream(func(w io.Writer, c []byte) error {
		_, err := w.Write(c)
		return err
	})
	parts := stream(func(w io.Writer, c []byte) error {
		for text := string(c); text != ""; {
			n := min(len(text), 1000)
			if _, err := io.WriteString(w, text[:n]); err != nil {
				return err
			}
			text = text[n:]
		}
		return nil
	})
	tests := []struct {
		name string
		adds []func(*testing.T, *memory.ImageBuilder, []byte)
	}{
		{name: "in memory", adds: []func(*testing.T, *memory.ImageBuilder, []byte){fill}},
		{name: "one write", adds: []func(*testing.T, *memory.ImageBuilder, []byte){whole}},
		{name: "string parts", adds: []func(*testing.T, *memory.ImageBuilder, []byte){parts}},
		{name: "mixed", adds: []func(*testing.T, *memory.ImageBuilder, []byte){fill, whole, parts, fill, parts}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			b := newImageBuilder(t, memtest.Local(t))
			for i, c := range contents {
				tc.adds[i%len(tc.adds)](t, b, c)
			}
			path := filepath.Join(t.TempDir(), "img")
			built := b.Build()
			if err := errors.Join(built.WriteFile(path), built.Close()); err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(readFile(t, path))
			if got := hex.EncodeToString(sum[:]); got != v070 {
				t.Errorf("file hashes to %s, want %s as written by v0.7.0", got, v070)
			}
			img, err := memory.OpenImage(path, "test")
			if err != nil {
				t.Fatal(err)
			}
			defer img.Close()
			for i, c := range contents {
				got, err := memory.Section[byte](img, i)
				if err != nil {
					t.Fatal(err)
				}
				if memory.ConstString(got) != string(c) {
					t.Errorf("section %d of %d bytes reads back differently", i, len(c))
				}
			}
		})
	}
}

func TestStreamedImageIsWrittenAgain(t *testing.T) {
	t.Parallel()

	b := newImageBuilder(t, memtest.Local(t))
	if err := b.StreamSection(5, func(w io.Writer) error {
		_, err := io.WriteString(w, "hello")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	img := b.Build()
	defer img.Close()
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first"), filepath.Join(dir, "second")
	for _, path := range []string{first, second} {
		if err := img.WriteFile(path); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(readFile(t, first), readFile(t, second)) {
		t.Error("the same image wrote different files")
	}
}

func TestStreamSectionIsNotReadableInMemory(t *testing.T) {
	t.Parallel()

	b := newImageBuilder(t, memtest.Local(t))
	if err := b.StreamSection(-1, nil); !errors.Is(err, memory.ErrNegativeLen) {
		t.Errorf("negative length: err = %v, want ErrNegativeLen", err)
	}
	for _, n := range []int{0, 3} {
		if err := b.StreamSection(n, func(io.Writer) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	img := b.Build()
	defer img.Close()
	for i := range img.Len() {
		if _, err := memory.Section[byte](img, i); !errors.Is(err, memory.ErrSectionStreamed) {
			t.Errorf("section %d: err = %v, want ErrSectionStreamed", i, err)
		}
	}
	if _, err := memory.Section[uint32](img, 1); !errors.Is(err, memory.ErrImageMismatch) {
		t.Errorf("uint32 for byte: err = %v, want ErrImageMismatch", err)
	}
}

func checkUntouched(t *testing.T, path, contents string) {
	t.Helper()
	if got := readFile(t, path); string(got) != contents {
		t.Errorf("target holds %q, want %q", got, contents)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("directory holds %v, want only the target", entries)
	}
}

func TestFailedStreamLeavesTargetUntouched(t *testing.T) {
	t.Parallel()

	errSource := errors.New("source failed")
	writeAll := func(parts ...string) func(io.Writer) error {
		return func(w io.Writer) error {
			for _, part := range parts {
				if _, err := io.WriteString(w, part); err != nil {
					return err
				}
			}
			return nil
		}
	}
	tests := []struct {
		name  string
		size  int
		write func(io.Writer) error
		want  error
		text  string
	}{
		{name: "nothing", size: 10, write: writeAll(), want: memory.ErrSectionSize, text: "section 1: 0 bytes written, want 10"},
		{name: "too few", size: 10, write: writeAll("1234", "56789"), want: memory.ErrSectionSize, text: "section 1: 9 bytes written, want 10"},
		{name: "too many", size: 10, write: writeAll("123456", "78901"), want: memory.ErrSectionSize, text: "section 1: 11 bytes written, want 10"},
		{name: "some in an empty section", size: 0, write: writeAll("1"), want: memory.ErrSectionSize, text: "section 1: 1 bytes written, want 0"},
		{name: "too many, error dropped", size: 2, write: func(w io.Writer) error {
			for _, part := range []string{"1", "234", "5"} {
				_, _ = w.Write([]byte(part))
			}
			return nil
		}, want: memory.ErrSectionSize, text: "section 1: 5 bytes written, want 2"},
		{name: "source fails", size: 1 << 20, write: func(w io.Writer) error {
			return errors.Join(writeAll(strings.Repeat("x", 1<<19))(w), errSource)
		}, want: errSource, text: "section 1: source failed"},
		{name: "source fails after every byte", size: 1, write: func(w io.Writer) error {
			return errors.Join(writeAll("1")(w), errSource)
		}, want: errSource, text: "section 1: source failed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			path := filepath.Join(t.TempDir(), "img")
			if err := os.WriteFile(path, []byte("old contents"), 0o600); err != nil {
				t.Fatal(err)
			}
			b := newImageBuilder(t, memtest.Local(t))
			if _, err := memory.MakeSection[uint64](b, 100); err != nil {
				t.Fatal(err)
			}
			if err := b.StreamSection(tc.size, tc.write); err != nil {
				t.Fatal(err)
			}
			img := b.Build()
			defer img.Close()
			err := img.WriteFile(path)
			if !errors.Is(err, tc.want) || !strings.Contains(err.Error(), tc.text) {
				t.Errorf("err = %v, want %v containing %q", err, tc.want, tc.text)
			}
			checkUntouched(t, path, "old contents")
		})
	}
}

func TestPanickingStreamLeavesTargetUntouched(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "img")
	if err := os.WriteFile(path, []byte("old contents"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := newImageBuilder(t, memtest.Local(t))
	if err := b.StreamSection(1, func(io.Writer) error { panic("source panicked") }); err != nil {
		t.Fatal(err)
	}
	img := b.Build()
	defer img.Close()
	mustPanic(t, "source panicked", func() { _ = img.WriteFile(path) })
	checkUntouched(t, path, "old contents")
}

func TestFailedRenameRemovesTemporaryFile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.MkdirAll(filepath.Join(target, "child"), 0o700); err != nil {
		t.Fatal(err)
	}
	img := buildImage(t, memtest.Local(t))
	defer img.Close()
	if err := img.WriteFile(target); err == nil {
		t.Error("WriteFile replaced a directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("directory holds %v, want only the target", entries)
	}
}

func streamChunks(b *memory.ImageBuilder, chunk []byte, chunks int) error {
	return b.StreamSection(len(chunk)*chunks, func(w io.Writer) error {
		for range chunks {
			if _, err := w.Write(chunk); err != nil {
				return err
			}
		}
		return nil
	})
}

func TestStreamSectionMemoryDoesNotGrowWithSize(t *testing.T) {
	const limit = 256 << 10
	chunk := bytes.Repeat([]byte("memory"), 1000)
	path := filepath.Join(t.TempDir(), "img")
	for _, chunks := range []int{100, 10_000} {
		a := memtest.Local(t)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		b := newImageBuilder(t, a)
		if err := streamChunks(b, chunk, chunks); err != nil {
			t.Fatal(err)
		}
		img := b.Build()
		if err := img.WriteFile(path); err != nil {
			t.Fatal(err)
		}
		runtime.ReadMemStats(&after)
		if got := after.TotalAlloc - before.TotalAlloc; got > limit {
			t.Errorf("%d byte section allocated %d bytes on the Go heap, want at most %d", len(chunk)*chunks, got, limit)
		}
		if got := a.Footprint().Mapped; got != 0 {
			t.Errorf("%d byte section mapped %d bytes, want 0", len(chunk)*chunks, got)
		}
		if err := img.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
