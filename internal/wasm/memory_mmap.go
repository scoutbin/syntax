//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package wasm

import (
	"context"
	"syscall"

	"github.com/tetratelabs/wazero/experimental"
)

// defaultMaxInstances is high: an instance holds only the memory its guest
// touched, so one per CPU costs little more than its compiled queries.
const defaultMaxInstances = 1 << 10

// withMemory makes the instances created with ctx keep their linear memory in
// an anonymous mapping of its maximum size. The mapping never moves, and the
// system commits its pages only when the guest first touches them, where a Go
// allocation of that size has the runtime prepare every page up front.
func withMemory(ctx context.Context) context.Context {
	return experimental.WithMemoryAllocator(ctx, experimental.MemoryAllocatorFunc(mapMemory))
}

func mapMemory(_, max uint64) experimental.LinearMemory {
	b, err := syscall.Mmap(-1, 0, int(max), syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_ANON|syscall.MAP_PRIVATE)
	if err != nil {
		// What the runtime would do itself: a Go allocation never moves either.
		return &linearMemory{buf: make([]byte, max)}
	}
	return &linearMemory{buf: b, mapped: true}
}

// linearMemory is a linear memory of fixed size and address.
type linearMemory struct {
	buf    []byte
	mapped bool
}

// Reallocate hands out the first size bytes. Bytes beyond what the guest has
// used were never written, so they are still zero.
func (m *linearMemory) Reallocate(size uint64) []byte {
	if size > uint64(len(m.buf)) {
		return nil
	}
	return m.buf[:size]
}

func (m *linearMemory) Free() {
	if m.mapped {
		_ = syscall.Munmap(m.buf)
	}
	m.buf, m.mapped = nil, false
}
