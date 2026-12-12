//go:build !(darwin || dragonfly || freebsd || linux || netbsd || openbsd)

package wasm

import "context"

// defaultMaxInstances is low: every instance takes the maximum size of its
// memory from the Go heap, which costs more than a further instance saves.
const defaultMaxInstances = 2

// withMemory leaves the linear memory to the runtime, which allocates its
// maximum size up front so that it never moves.
func withMemory(ctx context.Context) context.Context { return ctx }
