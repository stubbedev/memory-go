package memory_test

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"unsafe"

	memory "github.com/stubbedev/memory-go"
)

var benchPath = []byte("/srv/app/src/Controller/InvoiceController.php")

func BenchmarkBorrowStringLookup(b *testing.B) {
	seen := map[string]int{string(benchPath): 1}
	hits := 0
	b.Run("unsafe", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			hits += seen[unsafe.String(unsafe.SliceData(benchPath), len(benchPath))]
		}
	})
	b.Run("memory", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			hits += seen[memory.BorrowString(benchPath)]
		}
	})
}

type rawIdentity struct {
	p *byte
	n int
}

func BenchmarkIdentityLookup(b *testing.B) {
	text := string(benchPath)
	hits := 0
	b.Run("unsafe", func(b *testing.B) {
		b.ReportAllocs()
		seen := map[rawIdentity]int{{p: unsafe.StringData(text), n: len(text)}: 1}
		for b.Loop() {
			hits += seen[rawIdentity{p: unsafe.StringData(text), n: len(text)}]
		}
	})
	b.Run("memory", func(b *testing.B) {
		b.ReportAllocs()
		seen := map[memory.StringIdentity]int{memory.IdentityOf(text): 1}
		for b.Loop() {
			hits += seen[memory.IdentityOf(text)]
		}
	})
}

func BenchmarkBorrowBytesCopy(b *testing.B) {
	for _, n := range []int{8, 64, 1024} {
		words, input := make([]uint16, n), make([]byte, 2*n)
		b.Run("unsafe/"+strconv.Itoa(n), func(b *testing.B) {
			for b.Loop() {
				copy(words, unsafe.Slice((*uint16)(unsafe.Pointer(&input[0])), n))
			}
		})
		b.Run("memory/"+strconv.Itoa(n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				copy(memory.BorrowBytes(words), input)
			}
		})
		b.Run("binary/"+strconv.Itoa(n), func(b *testing.B) {
			for b.Loop() {
				for i := range words {
					words[i] = binary.LittleEndian.Uint16(input[2*i:])
				}
			}
		})
	}
}

func BenchmarkFillPixels(b *testing.B) {
	const pixels = 4096
	pix, bgr := alignedBytes(4*pixels), make([]byte, 3*pixels)
	b.Run("unsafe", func(b *testing.B) {
		for b.Loop() {
			src := bgr
			for i := range pixels {
				*(*uint32)(unsafe.Pointer(&pix[4*i])) = uint32(src[2]) | uint32(src[1])<<8 | uint32(src[0])<<16 | 0xff000000
				src = src[3:]
			}
		}
	})
	b.Run("memory", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			src := bgr
			words := memory.BorrowSlice[uint32](pix)
			for i := range words {
				words[i] = uint32(src[2]) | uint32(src[1])<<8 | uint32(src[0])<<16 | 0xff000000
				src = src[3:]
			}
		}
	})
	b.Run("binary", func(b *testing.B) {
		for b.Loop() {
			src := bgr
			for i := range pixels {
				binary.LittleEndian.PutUint32(pix[4*i:], uint32(src[2])|uint32(src[1])<<8|uint32(src[0])<<16|0xff000000)
				src = src[3:]
			}
		}
	})
}

func BenchmarkBorrowOne(b *testing.B) {
	raw := alignedBytes(64)
	var pair borrowPair
	total := 0
	b.Run("slice/unsafe", func(b *testing.B) {
		for b.Loop() {
			total += len(unsafe.Slice((*borrowPair)(unsafe.Pointer(unsafe.SliceData(raw))), len(raw)/8))
		}
	})
	b.Run("slice/memory", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			total += len(memory.BorrowSlice[borrowPair](raw))
		}
	})
	b.Run("range/memory", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			part, err := memory.BorrowRange[borrowPair](raw, 16, 2)
			if err != nil {
				b.Fatal(err)
			}
			total += len(part)
		}
	})
	b.Run("value/unsafe", func(b *testing.B) {
		for b.Loop() {
			total += copy(raw, unsafe.Slice((*byte)(unsafe.Pointer(&pair)), unsafe.Sizeof(pair)))
		}
	})
	b.Run("value/memory", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			total += copy(raw, memory.BorrowValueBytes(&pair))
		}
	})
}

func BenchmarkSettable(b *testing.B) {
	var x settableOuter
	f := reflect.ValueOf(&x).Elem().Field(1)
	b.Run("unsafe", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem().SetZero()
		}
	})
	b.Run("memory", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			memory.Settable(f).SetZero()
		}
	})
}

func BenchmarkConstFileHeader(b *testing.B) {
	const words = 12
	path := filepath.Join(b.TempDir(), "header")
	if err := os.WriteFile(path, make([]byte, 4*words), 0o600); err != nil {
		b.Fatal(err)
	}
	c, err := memory.OpenConstFile(path)
	if err != nil {
		b.Fatal(err)
	}
	defer c.Close()
	raw := c.Bytes()
	var header [words]uint32
	b.Run("plain", func(b *testing.B) {
		for b.Loop() {
			copy(memory.BorrowBytes(header[:]), raw)
		}
	})
	b.Run("atomic", func(b *testing.B) {
		for b.Loop() {
			for i := range header {
				header[i] = c.LoadUint32(4 * i)
			}
		}
	})
}
