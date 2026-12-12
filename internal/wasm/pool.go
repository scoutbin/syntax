package wasm

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"sync"
	"time"
)

// DefaultParseTimeout is the time limit of one parse.
const DefaultParseTimeout = 2 * time.Second

const defaultMaxInstances = 2

var (
	// ErrPoolClosed is returned by Get after Close.
	ErrPoolClosed = errors.New("wasm pool is closed")
	// ErrGrammar is returned by Get when the grammar could not be prepared.
	ErrGrammar = errors.New("grammar failed to load")
)

// Module is an embedded, gzipped WebAssembly module that is decompressed on first use.
// Share one Module between the pools that need it, such as the core.
type Module struct {
	bytes func() ([]byte, error)
}

func NewModule(gz []byte) *Module {
	return &Module{bytes: sync.OnceValues(func() ([]byte, error) {
		r, err := gzip.NewReader(bytes.NewReader(gz))
		if err != nil {
			return nil, err
		}
		return io.ReadAll(r)
	})}
}

type poolConfig struct {
	max          int
	parseTimeout time.Duration
	onCompile    func(symbol string)
}

// PoolOption configures a Pool.
type PoolOption func(*poolConfig)

// WithMaxInstances caps the instances of the pool, idle and in use. The default is
// defaultMaxInstances: every instance compiles its own queries and reserves its own
// memory, which costs more than a further instance saves.
func WithMaxInstances(n int) PoolOption {
	return func(c *poolConfig) { c.max = n }
}

// WithParseTimeout sets the time limit of one parse. The default is DefaultParseTimeout.
func WithParseTimeout(d time.Duration) PoolOption {
	return func(c *poolConfig) { c.parseTimeout = d }
}

// WithCompileHook calls f with the grammar symbol when the pool first compiles its
// modules.
func WithCompileHook(f func(symbol string)) PoolOption {
	return func(c *poolConfig) { c.onCompile = f }
}

// Pool hands out instances of one grammar. The modules are compiled on the first Get,
// once, and a compile failure is returned by every later Get.
type Pool struct {
	rt           *Runtime
	core, side   *Module
	symbol       string
	parseTimeout time.Duration
	onCompile    func(string)

	compile sync.Once
	rawCore []byte
	rawSide []byte
	err     error

	max     int
	mu      sync.Mutex
	idle    []*Instance
	total   int // instances alive or being linked
	linking bool
	changed chan struct{} // closed when idle, total or linking changes
	done    bool
}

// NewPool returns a pool of instances of the grammar in side, which exports symbol, on
// top of core.
func NewPool(rt *Runtime, core, side *Module, symbol string, opts ...PoolOption) *Pool {
	c := poolConfig{max: min(runtime.NumCPU(), defaultMaxInstances), parseTimeout: DefaultParseTimeout}
	for _, opt := range opts {
		opt(&c)
	}
	return &Pool{
		rt: rt, core: core, side: side, symbol: symbol,
		parseTimeout: c.parseTimeout,
		onCompile:    c.onCompile,
		max:          max(c.max, 1),
		changed:      make(chan struct{}),
	}
}

func (p *Pool) prepare(ctx context.Context) error {
	p.compile.Do(func() {
		if p.onCompile != nil {
			p.onCompile(p.symbol)
		}
		// The result is cached for every caller, so it must not depend on this caller's ctx.
		if err := p.build(context.WithoutCancel(ctx)); err != nil {
			p.err = fmt.Errorf("%w: %w", ErrGrammar, err)
		}
	})
	return p.err
}

func (p *Pool) build(ctx context.Context) (err error) {
	if p.rawCore, err = p.core.bytes(); err != nil {
		return fmt.Errorf("core: %w", err)
	}
	if p.rawSide, err = p.side.bytes(); err != nil {
		return fmt.Errorf("%s: %w", p.symbol, err)
	}
	if _, err = p.rt.compile(ctx, p.rawCore); err != nil {
		return fmt.Errorf("compile core: %w", err)
	}
	if _, err = p.rt.compile(ctx, p.rawSide); err != nil {
		return fmt.Errorf("compile %s: %w", p.symbol, err)
	}
	return nil
}

// Get returns an idle instance or links a new one. Only one instance is linked at a
// time, so a burst of callers shares the instances that become free instead of each
// linking its own. At the cap it waits for a Put or for ctx to end. Give every
// instance back with Put.
func (p *Pool) Get(ctx context.Context) (*Instance, error) {
	if err := p.prepare(ctx); err != nil {
		return nil, err
	}
	for {
		p.mu.Lock()
		if p.done {
			p.mu.Unlock()
			return nil, ErrPoolClosed
		}
		if n := len(p.idle); n > 0 {
			inst := p.idle[n-1]
			p.idle = p.idle[:n-1]
			p.mu.Unlock()
			return inst, nil
		}
		if !p.linking && p.total < p.max {
			p.linking = true
			p.total++
			p.mu.Unlock()
			return p.link(ctx)
		}
		changed := p.changed
		p.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (p *Pool) link(ctx context.Context) (*Instance, error) {
	inst, err := Link(ctx, p.rt, p.rawCore, p.rawSide, p.symbol)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.linking = false
	if err != nil {
		p.total--
	} else if p.done {
		p.total--
		inst.Close(ctx)
		err = ErrPoolClosed
	}
	p.signal()
	if err != nil {
		return nil, err
	}
	inst.parseTimeout = p.parseTimeout
	return inst, nil
}

// signal wakes the callers waiting in Get. The caller holds mu.
func (p *Pool) signal() {
	close(p.changed)
	p.changed = make(chan struct{})
}

// Put gives inst back. A broken instance, or any instance of a closed pool, is closed
// instead of kept.
func (p *Pool) Put(ctx context.Context, inst *Instance) {
	p.mu.Lock()
	keep := inst.broken == nil && !p.done
	if keep {
		p.idle = append(p.idle, inst)
	} else {
		p.total--
	}
	p.signal()
	p.mu.Unlock()
	if !keep {
		inst.Close(ctx)
	}
}

// Close closes the idle instances. Instances in use are closed when they are put back.
func (p *Pool) Close(ctx context.Context) error {
	p.mu.Lock()
	idle := p.idle
	p.idle, p.done = nil, true
	p.total -= len(idle)
	p.signal()
	p.mu.Unlock()
	var errs []error
	for _, inst := range idle {
		errs = append(errs, inst.Close(ctx))
	}
	return errors.Join(errs...)
}
