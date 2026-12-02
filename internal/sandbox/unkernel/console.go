package unkernel

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"math"
	"sync"
	"time"

	"github.com/kjanat/wazero/api"
)

// consoleInput pairs WASI stdin reads with the guest's clock and fd_read
// subscriptions. New input must wake a guest parked on a long idle timer.
type consoleInput struct {
	mu     sync.Mutex
	data   bytes.Buffer
	wake   chan struct{}
	closed bool
}

func (c *consoleInput) Write(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return 0, io.ErrClosedPipe
	}
	n, _ := c.data.Write(b)
	select {
	case c.wake <- struct{}{}:
	default:
	}
	return n, nil
}

func (c *consoleInput) Read(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.data.Read(b)
}
func (c *consoleInput) Close() error { c.mu.Lock(); c.closed = true; c.mu.Unlock(); return nil }
func (c *consoleInput) ready() bool  { c.mu.Lock(); defer c.mu.Unlock(); return c.data.Len() > 0 }
func (c *consoleInput) poll(ctx context.Context, mod api.Module, s []uint64) {
	in, out, n, result := uint32(s[0]), uint32(s[1]), uint32(s[2]), uint32(s[3])
	s[0] = 21
	if n == 0 || n > 32 {
		return
	}
	input, ok := mod.Memory().Read(in, n*48)
	if !ok {
		return
	}
	events, ok := mod.Memory().Read(out, n*32)
	if !ok {
		return
	}
	start := time.Now()
	var count uint32
	for {
		delay := time.Duration(1<<63 - 1)
		count = 0
		for i := range n {
			entry := input[i*48:]
			tag := entry[8]
			var ready bool
			errno := uint16(0)
			switch tag {
			case 0:
				wait := time.Duration(min(binary.LittleEndian.Uint64(entry[24:]), math.MaxInt64))
				if binary.LittleEndian.Uint16(entry[40:]) != 0 {
					errno = 58
					ready = true
				} else {
					left := wait - time.Since(start)
					delay = min(delay, left)
					ready = left <= 0
				}
			case 1:
				if binary.LittleEndian.Uint32(entry[16:]) != 0 {
					errno = 8
					ready = true
				} else {
					ready = c.ready()
				}
			default:
				errno = 58
				ready = true
			}
			if ready {
				event := events[count*32:][:32]
				clear(event)
				copy(event, entry[:8])
				event[10] = tag
				binary.LittleEndian.PutUint16(event[8:], errno)
				count++
			}
		}
		if count != 0 {
			break
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			s[0] = 27
			return
		case <-c.wake:
		case <-timer.C:
		}
		timer.Stop()
	}
	if mod.Memory().WriteUint32Le(result, count) {
		s[0] = 0
	}
}
