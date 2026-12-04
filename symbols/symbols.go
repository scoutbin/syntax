// Package symbols is the data model of the symbols, references and imports
// found in a file.
package symbols

import (
	"slices"
	"strings"

	"github.com/scoutbin/syntax/shape"
)

const (
	// MaxSignature is the longest signature, in bytes.
	MaxSignature = 200
	// MaxDoc is the longest doc text, in bytes.
	MaxDoc = 512
)

// Kind is the kind of a symbol. The values are in the order of the kind table, which
// ranking uses to break ties.
type Kind uint8

const (
	Function Kind = iota
	Method
	Class
	Interface
	Type
	Enum
	Constant
	Variable
	Field
	Module
	// Other is any definition tag that is not a kind. The symbol keeps the tag.
	Other
)

var kindNames = [...]string{"function", "method", "class", "interface", "type", "enum", "constant", "variable", "field", "module", "other"}

func (k Kind) String() string { return kindNames[k] }

// Callable reports whether a symbol of this kind has a body whose shape is
// compared.
func (k Kind) Callable() bool { return k == Function || k == Method }

// ParseKind returns the kind named name, which is a definition tag.
func ParseKind(name string) (Kind, bool) {
	i := slices.Index(kindNames[:], name)
	if i < 0 || Kind(i) == Other {
		return Other, false
	}
	return Kind(i), true
}

// Symbol is one definition. Lines count from 1 and ranges are inclusive.
type Symbol struct {
	Kind      Kind
	Tag       string // the definition tag of an Other symbol
	Name      string
	Container string
	Signature string
	// Spaced is set when the source has whitespace between the name and the
	// signature, which Signature itself leaves out.
	Spaced    bool
	Exported  bool
	Doc       string
	StartLine int
	EndLine   int
	// BodyLine is the line where the body starts, or 0 when the query has no @body.
	// The head of the symbol is StartLine through BodyLine.
	BodyLine int
	// Shape is the fingerprint of the body of a callable symbol, and the zero
	// Shape for any other.
	Shape shape.Shape
}

// Reference is a use of a name, as captured by @reference.<kind>.
type Reference struct {
	Kind string
	Name string
	Line int
}

// Import is an imported module or path, without quotes.
type Import struct {
	Path string
	Line int
}

// File is everything a query finds in one file, in source order. Partial is set when
// the file has syntax errors. Symbols outside the broken regions are still found.
type File struct {
	Symbols    []Symbol
	References []Reference
	Imports    []Import
	Partial    bool
	// Build is the build constraint of a Go file.
	Build Build
}

// Build is how the build constraints in the header of a file bear on whether
// the compiler reads it. Only Go files carry one.
type Build uint8

const (
	// BuildAll is a file without a build constraint.
	BuildAll Build = iota
	// BuildTagged is a file that a constraint limits to some builds.
	BuildTagged
	// BuildIgnored is a file that no normal build compiles: its constraint is
	// just the tag ignore.
	BuildIgnored
)

// SplitMember reads Type.member as a container and a name. Anything else is a
// name alone.
func SplitMember(s string) (container, name string) {
	if i := strings.LastIndex(s, "."); i > 0 && i < len(s)-1 {
		return s[:i], s[i+1:]
	}
	return "", s
}
