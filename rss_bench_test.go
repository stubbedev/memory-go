package memory_test

import (
	"bytes"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/memory-go/hashmap"
	"github.com/stubbedev/memory-go/internal/testkit"
	"github.com/stubbedev/memory-go/vector"
)

func BenchmarkRSSGrowVector256MiB(b *testing.B) {
	for b.Loop() {
		var a memory.Local
		base := testkit.Resident()
		v, err := vector.New[uint64](&a, 0)
		if err != nil {
			b.Fatal(err)
		}
		for i := range uint64(256 << 20 / 8) {
			if err := v.Push(i); err != nil {
				b.Fatal(err)
			}
		}
		testkit.ReportRSS(b, base)
		b.ReportMetric(float64(a.Footprint().Committed), "committed-bytes")
		if err := a.Close(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRSSMap1MEntries(b *testing.B) {
	for b.Loop() {
		var a memory.Local
		base := testkit.Resident()
		m, err := hashmap.New[uint64, uint64](&a, 0)
		if err != nil {
			b.Fatal(err)
		}
		for i := range uint64(1 << 20) {
			if err := m.Set(i, i); err != nil {
				b.Fatal(err)
			}
		}
		testkit.ReportRSS(b, base)
		b.ReportMetric(float64(a.Stats().Bytes)/(1<<20), "bytes/entry")
		if err := a.Close(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRSSWriteImage128MiB(b *testing.B) {
	chunk := bytes.Repeat([]byte("sections"), 128)
	const chunks = 128 << 10
	adds := []struct {
		name string
		add  func(*memory.ImageBuilder) error
	}{
		{name: "MakeSection", add: func(ib *memory.ImageBuilder) error {
			section, err := memory.MakeSection[byte](ib, len(chunk)*chunks)
			if err != nil {
				return err
			}
			for part := range slices.Chunk(section, len(chunk)) {
				copy(part, chunk)
			}
			return nil
		}},
		{name: "StreamSection", add: func(ib *memory.ImageBuilder) error {
			return streamChunks(ib, chunk, chunks)
		}},
	}
	for _, bc := range adds {
		b.Run(bc.name, func(b *testing.B) {
			b.ReportAllocs()
			path := filepath.Join(b.TempDir(), "img")
			for b.Loop() {
				var a memory.Local
				base := testkit.Resident()
				ib := newImageBuilder(b, &a)
				if err := bc.add(ib); err != nil {
					b.Fatal(err)
				}
				img := ib.Build()
				if err := img.WriteFile(path); err != nil {
					b.Fatal(err)
				}
				testkit.ReportRSS(b, base)
				if err := errors.Join(img.Close(), a.Close()); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
