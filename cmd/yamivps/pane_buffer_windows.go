package main

import (
	"io"
	"sync"
)

const (
	paneKeep   = 1 << 20   // screen content kept for a page that comes back
	paneUnread = 256 << 10 // a visible page slows the remote program down here
	paneChunk  = 16 << 10
)

// paneBuffer holds the recent output of one terminal, in memory only. While
// the page is visible the remote program waits for it. While the page is
// hidden or the screen is locked the program keeps running, and the oldest
// output is dropped instead.
type paneBuffer struct {
	mu            sync.Mutex
	wake          *sync.Cond
	data          []byte
	next          int // first byte the page has not read
	visible       bool
	closed, dropt bool
	news          chan struct{} // closed when a waiting page should look again
}

func newPaneBuffer() *paneBuffer {
	b := &paneBuffer{visible: true, news: make(chan struct{})}
	b.wake = sync.NewCond(&b.mu)
	return b
}

// announce ends every wait. The caller holds b.mu.
func (b *paneBuffer) announce() {
	close(b.news)
	b.news = make(chan struct{})
}

// pending reports the unread size and what to wait for when there is none.
func (b *paneBuffer) pending() (int, <-chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.data) - b.next, b.news
}
func (b *paneBuffer) Write(p []byte) (int, error) {
	n := 0
	b.mu.Lock()
	defer b.mu.Unlock()
	for len(p) > 0 {
		for b.visible && !b.closed && len(b.data)-b.next >= paneUnread {
			b.wake.Wait()
		}
		if b.closed {
			return n, io.ErrClosedPipe
		}
		size := min(len(p), paneChunk)
		b.data = append(b.data, p[:size]...)
		p, n = p[size:], n+size
		b.announce() // before this writer can block on a page that is waiting
		// Trim in larger steps so that a busy terminal is not copied each time.
		if len(b.data) > paneKeep+paneUnread {
			cut := len(b.data) - paneKeep
			kept := copy(b.data, b.data[cut:])
			clear(b.data[kept:])
			b.data = b.data[:kept]
			if b.next -= cut; b.next < 0 {
				b.next, b.dropt = 0, true
			}
		}
	}
	return n, nil
}

// take returns the next unread bytes and whether older output was dropped.
func (b *paneBuffer) take(limit int) ([]byte, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	size := min(limit, len(b.data)-b.next)
	if size <= 0 {
		return nil, false
	}
	out := append([]byte(nil), b.data[b.next:b.next+size]...)
	b.next += size
	gap := b.dropt
	b.dropt = false
	b.wake.Broadcast()
	return out, gap
}
func (b *paneBuffer) show(visible bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.visible = visible
	b.wake.Broadcast()
	b.announce()
}

// rewind replays what is still kept, for a page that was rebuilt.
func (b *paneBuffer) rewind() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.next = 0
}
func (b *paneBuffer) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	clear(b.data)
	b.data, b.next = nil, 0
	b.wake.Broadcast()
	b.announce()
}
