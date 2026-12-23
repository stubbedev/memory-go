package memory

import (
	"math/rand/v2"
	"testing"
	"unsafe"
)

func TestLiveTableMatchesMap(t *testing.T) {
	t.Parallel()

	region, err := osReserve(1<<30, osPageSize)
	if err != nil {
		t.Fatal(err)
	}
	defer osUnmap(region, 1<<30)
	addrs := make([]unsafe.Pointer, 4096)
	for i := range addrs {
		addrs[i] = unsafe.Add(region, i*osPageSize*7)
	}
	var table liveTable
	defer table.free()
	model := map[unsafe.Pointer]liveMapping{}
	rng := rand.New(rand.NewPCG(1, 2))
	for step := range 200_000 {
		p := addrs[rng.IntN(len(addrs))]
		m := liveMapping{reserved: step, size: step / 2}
		_, live := model[p]
		switch op := rng.IntN(3); {
		case op == 0 && !live:
			if err := table.reserve(table.n + 1); err != nil {
				t.Fatal(err)
			}
			table.insert(p, m)
			model[p] = m
		case op == 1 && live:
			if got := table.remove(p); got != model[p] {
				t.Fatalf("step %d: remove = %+v, want %+v", step, got, model[p])
			}
			delete(model, p)
		case op == 2 && live:
			table.update(p, m)
			model[p] = m
		}
		if table.n != len(model) {
			t.Fatalf("step %d: n = %d, want %d", step, table.n, len(model))
		}
		probe := addrs[rng.IntN(len(addrs))]
		got, ok := table.get(probe)
		want, wantOK := model[probe]
		if ok != wantOK || got != want {
			t.Fatalf("step %d: get = %+v, %v; want %+v, %v", step, got, ok, want, wantOK)
		}
	}
	if all := table.all(); len(all) != len(model) {
		t.Fatalf("all = %d entries, want %d", len(all), len(model))
	}
	for _, e := range table.all() {
		if model[e.base] != e.m {
			t.Fatalf("all yields %+v, model has %+v", e, model[e.base])
		}
	}
}

func TestLiveTableMisusePanics(t *testing.T) {
	t.Parallel()

	var table liveTable
	defer table.free()
	if err := table.reserve(1); err != nil {
		t.Fatal(err)
	}
	p := unsafe.Pointer(&table)
	for name, f := range map[string]func(){
		"update": func() { table.update(p, liveMapping{}) },
		"remove": func() { table.remove(p) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s of an absent mapping did not panic", name)
				}
			}()
			f()
		}()
	}
}
