// Package engine parses files with the embedded grammars. It owns one wasm
// runtime and a pool per language, created when the language is first used.
package engine

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/scoutbin/syntax/internal/extract"
	"github.com/scoutbin/syntax/internal/wasm"
	"github.com/scoutbin/syntax/lang"
	"github.com/scoutbin/syntax/lang/core"
	"github.com/scoutbin/syntax/shape"
	"github.com/scoutbin/syntax/symbols"
)

var (
	// ErrTimeout is wrapped by the error of a call whose parse ran out of the parse
	// timeout. A caller whose own context ended gets that context's error instead.
	ErrTimeout = wasm.ErrTimeout
	// ErrGrammar is wrapped by the error of a call for a language whose grammar failed to
	// load. Every call for that language fails the same way.
	ErrGrammar = wasm.ErrGrammar
)

// DefaultParseTimeout is the time limit of one parse unless WithParseTimeout sets another.
const DefaultParseTimeout = wasm.DefaultParseTimeout

// Option configures an Engine.
type Option func(*config)

type config struct {
	parseTimeout time.Duration
}

// WithParseTimeout sets the time limit of one parse. The default is DefaultParseTimeout.
func WithParseTimeout(d time.Duration) Option {
	return func(c *config) { c.parseTimeout = d }
}

// Engine extracts the symbols of files. It is safe for concurrent use.
type Engine struct {
	rt           *wasm.Runtime
	core         *wasm.Module
	parseTimeout time.Duration

	mu    sync.Mutex
	pools map[string]*wasm.Pool
}

// New returns an engine. Close it when done. A compiledDir keeps compiled
// grammars between calls and must be private to the current user. Empty means
// compile in memory.
func New(ctx context.Context, compiledDir string, opts ...Option) *Engine {
	c := config{parseTimeout: DefaultParseTimeout}
	for _, opt := range opts {
		opt(&c)
	}
	var rtOpts []wasm.Option
	if compiledDir != "" {
		rtOpts = append(rtOpts, wasm.WithCompilationCacheDir(compiledDir))
	}
	return &Engine{
		rt:           wasm.NewRuntime(ctx, rtOpts...),
		core:         wasm.NewModule(core.Wasm),
		parseTimeout: c.parseTimeout,
		pools:        map[string]*wasm.Pool{},
	}
}

// Extract parses src as language l. An error means the file could not be
// parsed, for example because it hit the time or memory limit. It wraps
// ErrTimeout when the parse ran out of time and ErrGrammar when the grammar
// failed to load.
func (e *Engine) Extract(ctx context.Context, l lang.Language, src []byte) (symbols.File, error) {
	pool := e.pool(l)
	inst, err := pool.Get(ctx)
	if err != nil {
		return symbols.File{}, err
	}
	defer pool.Put(ctx, inst)
	return extract.File(ctx, inst, l, src)
}

// Snippet reads src, a function in language l, and returns the shape of its
// body. ok is false when src does not parse without errors or defines no
// function with a body.
func (e *Engine) Snippet(ctx context.Context, l lang.Language, src []byte) (shape.Shape, bool, error) {
	pool := e.pool(l)
	inst, err := pool.Get(ctx)
	if err != nil {
		return shape.Shape{}, false, err
	}
	defer pool.Put(ctx, inst)
	return extract.Snippet(ctx, inst, l, src)
}

// Node is one node of a syntax tree.
type Node struct {
	Kind       string // grammar node type, or the literal text of an anonymous token
	Named      bool
	Depth      int
	Start, End int // byte offsets into src
}

// Nodes parses src as language l and returns every node of the tree in
// pre-order, anonymous tokens included. Syntax errors do not fail the call:
// ERROR and MISSING nodes are part of the result. An error means the file
// could not be parsed, for example because it hit the time or memory limit.
func (e *Engine) Nodes(ctx context.Context, l lang.Language, src []byte) ([]Node, error) {
	pool := e.pool(l)
	inst, err := pool.Get(ctx)
	if err != nil {
		return nil, err
	}
	defer pool.Put(ctx, inst)
	tree, err := inst.Parse(ctx, src)
	if err != nil {
		return nil, err
	}
	defer tree.Close(ctx)
	return nodes(ctx, inst, tree)
}

// ExtractNodes is Extract and Nodes on one parse. The nodes are returned only
// when want accepts the extracted file, and are nil otherwise.
func (e *Engine) ExtractNodes(ctx context.Context, l lang.Language, src []byte, want func(symbols.File) bool) (symbols.File, []Node, error) {
	pool := e.pool(l)
	inst, err := pool.Get(ctx)
	if err != nil {
		return symbols.File{}, nil, err
	}
	defer pool.Put(ctx, inst)
	tree, err := inst.Parse(ctx, src)
	if err != nil {
		return symbols.File{}, nil, err
	}
	defer tree.Close(ctx)
	f, err := extract.Tree(ctx, inst, l, tree, src)
	if err != nil || !want(f) {
		return f, nil, err
	}
	ns, err := nodes(ctx, inst, tree)
	return f, ns, err
}

func nodes(ctx context.Context, inst *wasm.Instance, tree *wasm.Tree) ([]Node, error) {
	raw, err := inst.Nodes(ctx, tree)
	if err != nil {
		return nil, err
	}
	out := make([]Node, len(raw))
	for i, n := range raw {
		kind, err := inst.SymbolName(ctx, n.Symbol)
		if err != nil {
			return nil, err
		}
		out[i] = Node{Kind: kind, Named: n.Named, Depth: int(n.Depth), Start: int(n.Start), End: int(n.End)}
	}
	return out, nil
}

func (e *Engine) pool(l lang.Language) *wasm.Pool {
	e.mu.Lock()
	defer e.mu.Unlock()
	p, ok := e.pools[l.ID]
	if !ok {
		p = wasm.NewPool(e.rt, e.core, wasm.NewModule(l.Wasm), l.Symbol, wasm.WithParseTimeout(e.parseTimeout))
		e.pools[l.ID] = p
	}
	return p
}

// Close releases every pool and the runtime.
func (e *Engine) Close(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	var errs []error
	for _, p := range e.pools {
		errs = append(errs, p.Close(ctx))
	}
	errs = append(errs, e.rt.Close(ctx))
	return errors.Join(errs...)
}
