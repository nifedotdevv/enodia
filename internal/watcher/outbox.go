package watcher

import "sync"

// outbox holds results until the consumer takes them, so emitting never
// blocks the engine. If the consumer falls behind, a newer result replaces
// a waiting one with the same key (the same agent's update or removal, the
// same agent's error, the latest check), and moves to the back of the
// queue. Every result carries the full overlap and conflict picture, so
// the last one delivered is always the latest state, and the queue never
// holds more than a few results per agent.
type outbox struct {
	mu      sync.Mutex
	keys    []string
	pending map[string]Result
	notify  chan struct{}
}

func newOutbox() *outbox {
	return &outbox{pending: map[string]Result{}, notify: make(chan struct{}, 1)}
}

// resultKey says which waiting result a new one replaces.
func resultKey(r Result) string {
	switch r.Kind {
	case ResultUpdated, ResultRemoved:
		return "agent\x00" + r.Agent.ID
	case ResultError:
		return "error\x00" + r.Agent.ID
	}
	return string(r.Kind)
}

// put queues r; it never blocks.
func (o *outbox) put(r Result) {
	key := resultKey(r)
	o.mu.Lock()
	if _, waiting := o.pending[key]; waiting {
		for i, k := range o.keys {
			if k == key {
				o.keys = append(o.keys[:i], o.keys[i+1:]...)
				break
			}
		}
	}
	o.keys = append(o.keys, key)
	o.pending[key] = r
	o.mu.Unlock()
	select {
	case o.notify <- struct{}{}:
	default:
	}
}

// pop takes the oldest waiting result.
func (o *outbox) pop() (Result, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.keys) == 0 {
		return Result{}, false
	}
	key := o.keys[0]
	o.keys = o.keys[1:]
	r := o.pending[key]
	delete(o.pending, key)
	return r, true
}

// len reports how many results are waiting.
func (o *outbox) len() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.keys)
}
