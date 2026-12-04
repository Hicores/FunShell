package sshclient

import (
	"context"
	"io"
	"sync"
)

// Close raw sockets before SSH channels so an unresponsive peer cannot leave
// channel-close requests, handshakes, or goroutines waiting on the network.
type resources struct {
	mu     sync.Mutex
	closed bool
	items  []io.Closer
}

func (r *resources) add(item io.Closer) error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		item.Close()
		return context.Canceled
	}
	r.items = append(r.items, item)
	r.mu.Unlock()
	return nil
}

func (r *resources) Close() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	items := r.items
	r.items = nil
	r.mu.Unlock()
	for _, item := range items {
		item.Close()
	}
	return nil
}
