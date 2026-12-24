package api

import (
	"fmt"
	"net/http"
	"sync"
	"time"
)

// Hub tells connected browsers that something changed. It carries no data;
// browsers refetch what they are showing.
type Hub struct {
	mu   sync.Mutex
	subs map[chan struct{}]struct{}
}

func NewHub() *Hub { return &Hub{subs: map[chan struct{}]struct{}{}} }

// Notify never blocks: a subscriber that is already due an update gets just one.
func (h *Hub) Notify() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.subs {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

func (h *Hub) serve(w http.ResponseWriter, r *http.Request) {
	c := make(chan struct{}, 1)
	h.mu.Lock()
	h.subs[c] = struct{}{}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.subs, c)
		h.mu.Unlock()
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(w)
	end := time.After(eventsMaxAge)
	beat := time.NewTicker(25 * time.Second)
	defer beat.Stop()
	fmt.Fprint(w, ": connected\n\n")
	for {
		if rc.Flush() != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-end:
			return
		case <-beat.C:
			fmt.Fprint(w, ": keep-alive\n\n")
		case <-c:
			fmt.Fprint(w, "data: change\n\n")
			// Collapse bursts, such as Flux updating several conditions at once.
			select {
			case <-r.Context().Done():
				return
			case <-time.After(300 * time.Millisecond):
			}
		}
	}
}
