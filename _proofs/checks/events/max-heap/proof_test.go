//proof:target internal/eventsapi

package eventsapi

import (
	"maps"
	"math/rand/v2"
	"testing"
)

// heapItem is an item with a key that may repeat and an identity that does not.
type heapItem struct {
	key int64
	id  int
}

// TestProofMaxHeap checks HEAP-1 to HEAP-4 over random push and pop
// sequences with repeated keys: the order holds after every operation, pop
// returns a largest item, and the items are exactly those pushed and not
// popped.
func TestProofMaxHeap(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(17, 18))

	for run := range 300 {
		heap := newMaxHeap(func(item heapItem) int64 { return item.key })
		held := map[int]int64{}
		next := 0

		for range 200 {
			if heap.size() == 0 || random.IntN(3) > 0 {
				item := heapItem{key: random.Int64N(1 + int64(run%20)), id: next}
				next++
				held[item.id] = item.key
				heap.push(item)
			} else {
				top := heap.pop()
				for _, key := range held {
					if key > top.key {
						t.Fatalf("run %d: popped key %d while %d was held", run, top.key, key)
					}
				}

				if _, ok := held[top.id]; !ok {
					t.Fatalf("run %d: popped item %d, which was not held", run, top.id)
				}

				delete(held, top.id)
			}

			for i := 1; i < heap.size(); i++ {
				if heap.items[i].key > heap.items[(i-1)/2].key {
					t.Fatalf("run %d: item %d exceeds its parent", run, i)
				}
			}

			items := map[int]int64{}
			for _, item := range heap.items {
				items[item.id] = item.key
			}

			if len(items) != heap.size() || !maps.Equal(items, held) {
				t.Fatalf("run %d: the heap holds %v, want %v", run, heap.items, held)
			}
		}
	}
}
