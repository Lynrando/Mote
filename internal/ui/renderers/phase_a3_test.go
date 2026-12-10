package renderers

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestPhaseA3LRUCacheGetOrInsertRunsFactoryUnlocked(t *testing.T) {
	cache := newLRUCache[string, int](4)
	entered := make(chan struct{})
	release := make(chan struct{})

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		v, existed := cache.GetOrInsert("slow", func() int {
			close(entered)
			<-release
			return 42
		})
		if existed || v != 42 {
			t.Errorf("unexpected slow result: val=%d existed=%v", v, existed)
		}
	}()

	<-entered
	// Concurrent insert of a distinct key must not deadlock or block on slow makeVal.
	vFast, existedFast := cache.GetOrInsert("fast", func() int { return 7 })
	if existedFast || vFast != 7 {
		t.Fatalf("unexpected fast result: val=%d existed=%v", vFast, existedFast)
	}
	close(release)
	wg.Wait()

	// Racing inserts for the same key converge on the first inserted value.
	var calls atomic.Int32
	gate := make(chan struct{})
	results := make(chan int, 2)
	for i := 0; i < 2; i++ {
		id := i + 10
		wg.Add(1)
		go func(val int) {
			defer wg.Done()
			got, _ := cache.GetOrInsert("race", func() int {
				if calls.Add(1) == 2 {
					close(gate)
				} else {
					<-gate
				}
				return val
			})
			results <- got
		}(id)
	}
	wg.Wait()
	close(results)
	first := <-results
	second := <-results
	if first != second {
		t.Fatalf("expected racing GetOrInsert callers to receive identical value, got %d vs %d", first, second)
	}
}

func TestPhaseA3MathLayoutCacheQuantizedLRU(t *testing.T) {
	b1, _ := LayoutMathCached(`a^2 + b^2 = c^2`, 16.04, false)
	b2, _ := LayoutMathCached(`a^2 + b^2 = c^2`, 16.21, false)
	if b1 == nil || b2 == nil {
		t.Fatal("expected non-nil laid-out MathBox")
	}
	if b1 != b2 {
		t.Fatal("expected font sizes within same 0.5pt bucket (16.04 and 16.21) to share LRU entry")
	}
	if mathLayoutCache.cap != 512 {
		t.Fatalf("expected mathLayoutCache cap 512, got %d", mathLayoutCache.cap)
	}
}
