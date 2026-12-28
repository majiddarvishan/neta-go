package gofirst

// Heap membership and indices share the pending map's entry/owner locks.
// Removal clears the backing slot so completed requests are not retained.
type pendingDeadlines []*pendingRequest

func (h *pendingDeadlines) add(p *pendingRequest) {
	p.deadlineIndex = len(*h)
	*h = append(*h, p)
	h.up(p.deadlineIndex)
}

func (h *pendingDeadlines) remove(p *pendingRequest) {
	i := p.deadlineIndex
	if i < 0 {
		return
	}
	last := len(*h) - 1
	if i != last {
		(*h)[i] = (*h)[last]
		(*h)[i].deadlineIndex = i
	}
	(*h)[last] = nil
	*h = (*h)[:last]
	p.deadlineIndex = -1
	if i < last && !h.down(i) {
		h.up(i)
	}
}

func (h pendingDeadlines) swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].deadlineIndex, h[j].deadlineIndex = i, j
}

func (h pendingDeadlines) up(i int) {
	for i > 0 {
		parent := (i - 1) / 2
		if !h[i].deadline.Before(h[parent].deadline) {
			return
		}
		h.swap(i, parent)
		i = parent
	}
}

func (h pendingDeadlines) down(i int) bool {
	start := i
	for {
		child := 2*i + 1
		if child >= len(h) {
			return i != start
		}
		if right := child + 1; right < len(h) && h[right].deadline.Before(h[child].deadline) {
			child = right
		}
		if !h[child].deadline.Before(h[i].deadline) {
			return i != start
		}
		h.swap(i, child)
		i = child
	}
}
