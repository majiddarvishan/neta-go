package gofirst

// busyQueue stores only the sequence of each bodyless rejection. Its ring grows
// on demand up to the configured per-session/owner slot limit, and reuses slots
// on dequeue; traffic history cannot grow the backing store.
// The entry and owner locks protect every operation.
type busyQueue struct {
	sequences   []uint32
	head, count int
}

func (q *busyQueue) push(sequence uint32, limit int) {
	if q.count == len(q.sequences) {
		size := len(q.sequences) * 2
		if size < 4 {
			size = 4
		}
		if size > limit {
			size = limit
		}
		next := make([]uint32, size)
		for i := 0; i < q.count; i++ {
			next[i] = q.sequences[(q.head+i)%len(q.sequences)]
		}
		q.sequences, q.head = next, 0
	}
	q.sequences[(q.head+q.count)%len(q.sequences)] = sequence
	q.count++
}

func (q *busyQueue) pop() uint32 {
	sequence := q.sequences[q.head]
	q.sequences[q.head] = 0
	q.head = (q.head + 1) % len(q.sequences)
	q.count--
	return sequence
}
