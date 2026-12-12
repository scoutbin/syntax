package engine_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/scoutbin/syntax/engine"
	"github.com/scoutbin/syntax/lang"
	"github.com/scoutbin/syntax/symbols"
)

func nodes(t *testing.T, id, src string) []engine.Node {
	t.Helper()
	ctx := context.Background()
	e := engine.New(ctx, "")
	t.Cleanup(func() { e.Close(ctx) })
	l, ok := lang.ByID(id)
	if !ok {
		t.Fatalf("unknown language %q", id)
	}
	got, err := e.Nodes(ctx, l, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestNodes(t *testing.T) {
	testcases := []struct {
		name  string
		lang  string
		src   string
		kind  string
		named bool
		text  string
	}{
		{"go if", "go", "package p\nfunc f(a, b bool) {\n\tif a && b {\n\t}\n}\n", "if_statement", true, "if a && b {\n\t}"},
		{"go anonymous operator", "go", "package p\nfunc f(a, b bool) bool { return a && b }\n", "&&", false, "&&"},
		{"python if", "python", "def f(a, b):\n    if a and b:\n        pass\n", "if_statement", true, "if a and b:\n        pass"},
		{"python anonymous keyword", "python", "def f(a, b):\n    return a and b\n", "and", false, "and"},
		{"typescript ternary", "typescript", "const x = a ? b : c;\n", "ternary_expression", true, "a ? b : c"},
	}
	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			got := nodes(t, tc.lang, tc.src)
			if got[0].Depth != 0 || got[0].Start != 0 {
				t.Fatalf("root %+v, want depth 0 at offset 0", got[0])
			}
			var parents []int // indexes of the open ancestors
			for i, n := range got {
				if n.Start > n.End || n.End > len(tc.src) {
					t.Fatalf("node %d %+v outside the source", i, n)
				}
				if i > 0 && n.Depth > got[i-1].Depth+1 {
					t.Fatalf("node %d jumps from depth %d to %d", i, got[i-1].Depth, n.Depth)
				}
				parents = parents[:min(len(parents), n.Depth)]
				if n.Depth > 0 {
					p := got[parents[n.Depth-1]]
					if n.Start < p.Start || n.End > p.End {
						t.Fatalf("node %d %+v lies outside its parent %+v", i, n, p)
					}
				}
				parents = append(parents, i)
			}
			for _, n := range got {
				if n.Kind == tc.kind && n.Named == tc.named {
					if text := tc.src[n.Start:n.End]; text != tc.text {
						t.Fatalf("%s spans %q, want %q", tc.kind, text, tc.text)
					}
					return
				}
			}
			t.Fatalf("no %s node (named %v) in %d nodes", tc.kind, tc.named, len(got))
		})
	}
}

func TestNodesSyntaxError(t *testing.T) {
	testcases := []struct {
		name string
		lang string
		src  string
	}{
		{"go", "go", "package p\nfunc f( {\n"},
		{"python", "python", "x = = 1\n"},
	}
	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			for _, n := range nodes(t, tc.lang, tc.src) {
				if n.Kind == "ERROR" {
					return
				}
			}
			t.Fatal("no ERROR node")
		})
	}
}

func TestExtractNodes(t *testing.T) {
	const src = "package p\nfunc f(a, b bool) bool { return a && b }\n"
	testcases := []struct {
		name string
		want bool
	}{
		{"accepted", true},
		{"declined", false},
	}
	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			e := engine.New(ctx, "")
			t.Cleanup(func() { e.Close(ctx) })
			l, _ := lang.ByID("go")
			wantNodes, err := e.Nodes(ctx, l, []byte(src))
			if err != nil {
				t.Fatal(err)
			}
			wantFile, err := e.Extract(ctx, l, []byte(src))
			if err != nil {
				t.Fatal(err)
			}
			file, got, err := e.ExtractNodes(ctx, l, []byte(src), func(symbols.File) bool { return tc.want })
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(file, wantFile) {
				t.Fatalf("file %+v, want %+v", file, wantFile)
			}
			if !tc.want {
				if got != nil {
					t.Fatalf("got %d nodes, want none", len(got))
				}
				return
			}
			if !reflect.DeepEqual(got, wantNodes) {
				t.Fatalf("nodes differ from Nodes")
			}
		})
	}
}
