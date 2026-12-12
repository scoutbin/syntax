package extract

import (
	"bytes"
	"cmp"
	"context"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/scoutbin/syntax/internal/text"
	"github.com/scoutbin/syntax/internal/wasm"
	"github.com/scoutbin/syntax/lang"
	"github.com/scoutbin/syntax/symbols"
)

// File parses src with inst, which holds the grammar of l, and runs the tags query of l.
func File(ctx context.Context, inst *wasm.Instance, l lang.Language, src []byte) (symbols.File, error) {
	tree, err := inst.Parse(ctx, src)
	if err != nil {
		return symbols.File{}, err
	}
	defer tree.Close(ctx)
	return Tree(ctx, inst, l, tree, src)
}

// Tree extracts the symbols of an already parsed tree.
func Tree(ctx context.Context, inst *wasm.Instance, l lang.Language, tree *wasm.Tree, src []byte) (symbols.File, error) {
	partial, err := inst.HasError(ctx, tree)
	if err != nil {
		return symbols.File{}, err
	}
	query, err := inst.CachedQuery(ctx, string(l.Tags))
	if err != nil {
		return symbols.File{}, err
	}
	caps, err := inst.Captures(ctx, tree, query)
	if err != nil {
		return symbols.File{}, err
	}
	b := builder{lang: l.ID, src: src, lines: text.NewLines(src), defIndex: map[[2]uint32]int{}, exportNames: map[string]bool{}}
	for start := 0; start < len(caps); {
		end := start + 1
		for end < len(caps) && caps[end].Match == caps[start].Match {
			end++
		}
		b.add(query, caps[start:end])
		start = end
	}
	f := b.finish()
	f.Partial = partial
	if l.ID == "go" {
		f.Build = goBuild(src)
	}
	if err := b.shapes(ctx, inst, tree, f.Symbols); err != nil {
		return symbols.File{}, err
	}
	return f, nil
}

// span is a captured node.
type span struct {
	start, end       uint32 // bytes
	startRow, endRow uint32
}

func spanOf(c wasm.Capture) span {
	return span{c.StartByte, c.EndByte, c.Start.Row, c.End.Row}
}

func (s span) contains(o span) bool { return s.start <= o.start && o.end <= s.end }

// definition is one definition match, before its container and doc are resolved.
type definition struct {
	span, name span
	pattern    uint32
	kind       symbols.Kind
	tag        string
	owner      *span
	body       *span
	docs       []span
	hasDoc     bool // the match itself captured @doc
	exported   bool
	parent     *definition
}

type positioned[T any] struct {
	pos uint32
	val T
}

type builder struct {
	lang  string
	src   []byte
	lines text.Lines

	defs          []*definition
	defIndex      map[[2]uint32]int // name node to its index in defs
	docs          []span            // @doc captures outside a definition match
	refs          []positioned[symbols.Reference]
	imports       []positioned[symbols.Import]
	exportDecls   []span // internal captures, see exported
	exportNames   map[string]bool
	hiddenMembers []span
}

func (b *builder) text(s span) string { return string(b.src[s.start:s.end]) }

func (b *builder) add(q *wasm.Query, group []wasm.Capture) {
	var (
		def, name, owner, body *span
		defTag, refKind        string
		docs, imports          []span
		exported               bool
	)
	for _, c := range group {
		s := spanOf(c)
		capture := q.CaptureName(c.Index)
		switch {
		case capture == "name":
			if name == nil {
				name = &s
			}
		case capture == "owner":
			owner = &s
		case capture == "body":
			body = &s
		case capture == "doc":
			docs = append(docs, s)
		case capture == "exported":
			exported = true
		case capture == "import":
			imports = append(imports, s)
		case capture == "_export_decl":
			b.exportDecls = append(b.exportDecls, s)
		case capture == "_hidden_member":
			b.hiddenMembers = append(b.hiddenMembers, s)
		case capture == "_export_name":
			b.exportNames[b.text(s)] = true
		case strings.HasPrefix(capture, "definition."):
			def, defTag = &s, capture[len("definition."):]
		case strings.HasPrefix(capture, "reference."):
			refKind = capture[len("reference."):]
		}
	}
	for _, s := range imports {
		b.imports = append(b.imports, positioned[symbols.Import]{s.start, symbols.Import{Path: unquote(b.text(s)), Line: int(s.startRow) + 1}})
	}
	switch {
	case def != nil && name != nil:
		d := &definition{span: *def, name: *name, pattern: group[0].Pattern, owner: owner, body: body, docs: docs, hasDoc: len(docs) > 0, exported: exported}
		d.kind, _ = symbols.ParseKind(defTag)
		if d.kind == symbols.Other {
			d.tag = defTag
		}
		b.addDefinition(d)
	case def == nil && refKind != "" && name != nil:
		b.refs = append(b.refs, positioned[symbols.Reference]{name.start, symbols.Reference{Kind: refKind, Name: b.text(*name), Line: int(name.startRow) + 1}})
	case def == nil:
		b.docs = append(b.docs, docs...)
	}
}

// addDefinition keeps one definition per name node. When patterns overlap, the one that
// comes last in the query wins, so a query can state a general pattern and refine it below.
func (b *builder) addDefinition(d *definition) {
	key := [2]uint32{d.name.start, d.name.end}
	i, ok := b.defIndex[key]
	switch {
	case !ok:
		b.defIndex[key] = len(b.defs)
		b.defs = append(b.defs, d)
	case d.pattern > b.defs[i].pattern:
		b.defs[i] = d
	}
}

// finish orders the definitions, resolves containers and docs, and builds the result.
func (b *builder) finish() symbols.File {
	slices.SortFunc(b.defs, func(x, y *definition) int {
		return cmp.Or(cmp.Compare(x.span.start, y.span.start), cmp.Compare(y.span.end, x.span.end), cmp.Compare(x.name.start, y.name.start))
	})
	slices.SortFunc(b.docs, func(x, y span) int { return cmp.Compare(x.start, y.start) })
	b.resolve()

	var f symbols.File
	for _, d := range b.defs {
		f.Symbols = append(f.Symbols, b.symbol(d))
	}
	f.References = sorted(b.refs)
	f.Imports = sorted(b.imports)
	return f
}

// sorted returns the values in source order, without repeats of one position.
func sorted[T comparable](items []positioned[T]) []T {
	slices.SortStableFunc(items, func(x, y positioned[T]) int { return cmp.Compare(x.pos, y.pos) })
	var out []T
	for i, it := range items {
		if i > 0 && it == items[i-1] {
			continue
		}
		out = append(out, it.val)
	}
	return out
}

// resolve sets the parent of every definition, the nearest definition that strictly
// contains it, and gives each standalone @doc to the smallest definition around it or,
// failing that, to the one that starts on the line below it. Definitions and docs are
// visited in source order, so one stack of open definitions serves both.
func (b *builder) resolve() {
	firstOnRow := map[uint32]*definition{}
	for _, d := range b.defs {
		if _, ok := firstOnRow[d.span.startRow]; !ok {
			firstOnRow[d.span.startRow] = d
		}
	}
	var open []*definition
	closeBefore := func(pos uint32) {
		for len(open) > 0 && open[len(open)-1].span.end <= pos {
			open = open[:len(open)-1]
		}
	}
	next := 0
	attach := func(doc span) {
		closeBefore(doc.start)
		target := firstOnRow[doc.endRow+1]
		if n := len(open); n > 0 && open[n-1].span.contains(doc) {
			target = open[n-1]
		}
		if target != nil && !target.hasDoc {
			target.docs = append(target.docs, doc)
		}
	}
	for _, d := range b.defs {
		for next < len(b.docs) && b.docs[next].start < d.span.start {
			attach(b.docs[next])
			next++
		}
		closeBefore(d.span.start)
		for i := len(open) - 1; i >= 0; i-- {
			if open[i].span != d.span && open[i].span.contains(d.span) {
				d.parent = open[i]
				break
			}
		}
		open = append(open, d)
	}
	for ; next < len(b.docs); next++ {
		attach(b.docs[next])
	}
}

func (b *builder) symbol(d *definition) symbols.Symbol {
	s := symbols.Symbol{
		Kind:      d.kind,
		Tag:       d.tag,
		Name:      b.text(d.name),
		StartLine: int(d.span.startRow) + 1,
		EndLine:   int(d.span.endRow) + 1,
	}
	switch {
	case d.owner != nil:
		s.Container = b.text(*d.owner)
	case d.parent != nil:
		s.Container = b.text(d.parent.name)
	}
	if d.body != nil {
		s.BodyLine = int(d.body.startRow) + 1
	}
	s.Signature, s.Spaced = b.signature(d)
	s.Exported = d.exported || b.exported(d, s.Name)
	s.Doc = b.doc(d, s.StartLine)
	return s
}

// siblingNames matches the names that follow one in a declaration of several, as in
// `const a, b = 1, 2`.
var siblingNames = regexp.MustCompile(`^(?:[ \t]*,[ \t]*[\p{L}_][\p{L}\p{N}_]*)+`)

// signature is the text from the end of the name to the start of the body, or to the end
// of the name's line when there is no body, with whitespace collapsed. Without a body,
// sibling names after the name are skipped. spaced tells whether whitespace came before
// the signature.
func (b *builder) signature(d *definition) (sig string, spaced bool) {
	start, end := d.name.end, uint32(len(b.src))
	switch {
	case d.body != nil:
		end = d.body.start
	default:
		if i := bytes.IndexByte(b.src[start:], '\n'); i >= 0 {
			end = start + uint32(i)
		}
		start += uint32(len(siblingNames.Find(b.src[start:end])))
	}
	if end <= start {
		return "", false
	}
	raw := string(b.src[start:end])
	sig = strings.Join(strings.Fields(raw), " ")
	return cut(sig, symbols.MaxSignature), sig != "" && len(strings.TrimLeftFunc(raw, unicode.IsSpace)) < len(raw)
}

func unquote(s string) string {
	if len(s) >= 2 && strings.ContainsRune("\"'`", rune(s[0])) && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

// cut shortens s to at most n bytes at a character boundary.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
