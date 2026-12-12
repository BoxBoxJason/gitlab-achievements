package eventsapi

import (
	"math/rand/v2"
	"slices"
	"testing"
)

func TestMaxHeap_PopsInDescendingOrder(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(5, 6))
	heap := newMaxHeap(func(n int) int64 { return int64(n) })

	pushed := make([]int, 0, 500)

	for range 500 {
		n := random.IntN(100)
		pushed = append(pushed, n)
		heap.push(n)
	}

	slices.Sort(pushed)
	slices.Reverse(pushed)

	for i, want := range pushed {
		if top := heap.peek(); top != want {
			t.Fatalf("pop %d: expected %d on top, got %d", i, want, top)
		}

		if got := heap.pop(); got != want {
			t.Fatalf("pop %d: expected %d, got %d", i, want, got)
		}
	}

	if heap.size() != 0 {
		t.Errorf("expected an empty heap, %d left", heap.size())
	}
}
