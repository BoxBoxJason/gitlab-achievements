package eventsapi

// maxHeap is a binary heap of items, the item with the highest key on top.
//
// Proof: HEAP-1, HEAP-2, HEAP-3 in _proofs/Proofs/Events/MaxHeap.lean.
type maxHeap[T any] struct {
	key   func(T) int64
	items []T
}

// newMaxHeap returns an empty heap ordering items by key.
func newMaxHeap[T any](key func(T) int64) *maxHeap[T] {
	return &maxHeap[T]{key: key}
}

// size returns how many items the heap holds.
func (h *maxHeap[T]) size() int {
	return len(h.items)
}

// peek returns the top item. The heap must not be empty.
func (h *maxHeap[T]) peek() T {
	return h.items[0]
}

// push adds item.
func (h *maxHeap[T]) push(item T) {
	h.items = append(h.items, item)

	for child := len(h.items) - 1; child > 0; {
		parent := (child - 1) / 2 //nolint:mnd // binary heap index arithmetic
		if h.key(h.items[parent]) >= h.key(h.items[child]) {
			break
		}

		h.items[parent], h.items[child] = h.items[child], h.items[parent]
		child = parent
	}
}

// pop removes and returns the top item. The heap must not be empty.
func (h *maxHeap[T]) pop() T {
	top := h.items[0]
	last := len(h.items) - 1
	h.items[0] = h.items[last]
	h.items = h.items[:last]

	parent := 0

	for {
		largest := parent

		for _, child := range []int{2*parent + 1, 2*parent + 2} {
			if child < len(h.items) && h.key(h.items[child]) > h.key(h.items[largest]) {
				largest = child
			}
		}

		if largest == parent {
			return top
		}

		h.items[parent], h.items[largest] = h.items[largest], h.items[parent]
		parent = largest
	}
}
