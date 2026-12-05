package engine_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/scoutbin/syntax/engine"
	"github.com/scoutbin/syntax/lang"
)

func TestExtractErrors(t *testing.T) {
	goLang, ok := lang.ByID("go")
	if !ok {
		t.Fatal("go is not registered")
	}
	large := append([]byte("package p\n"), bytes.Repeat([]byte("var x = 1\n"), 60_000)...)
	medium := append([]byte("package p\n"), bytes.Repeat([]byte("var x = 1\n"), 20_000)...)
	small := []byte("package p\n\nfunc F() {}\n")
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	brokenGrammar := lang.Language{ID: "broken", Symbol: "tree_sitter_broken", Wasm: []byte("not gzip")}

	testcases := []struct {
		name        string
		opts        []engine.Option
		lang        lang.Language
		ctx         context.Context
		src         []byte
		wantErr     bool
		wantTimeout bool
		wantGrammar bool
	}{
		{name: "default timeout parses", lang: goLang, ctx: context.Background(), src: small},
		{name: "custom timeout parses", opts: []engine.Option{engine.WithParseTimeout(time.Minute)}, lang: goLang, ctx: context.Background(), src: medium},
		{name: "1ns timeout", opts: []engine.Option{engine.WithParseTimeout(time.Nanosecond)}, lang: goLang, ctx: context.Background(), src: large, wantErr: true, wantTimeout: true},
		{name: "cancelled caller", lang: goLang, ctx: cancelled, src: large, wantErr: true},
		{name: "cancelled caller with tiny timeout", opts: []engine.Option{engine.WithParseTimeout(time.Nanosecond)}, lang: goLang, ctx: cancelled, src: large, wantErr: true},
		{name: "broken grammar", lang: brokenGrammar, ctx: context.Background(), src: small, wantErr: true, wantGrammar: true},
	}
	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			e := engine.New(context.Background(), "", tc.opts...)
			t.Cleanup(func() { e.Close(context.Background()) })
			_, err := e.Extract(tc.ctx, tc.lang, tc.src)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, want error: %v", err, tc.wantErr)
			}
			if got := errors.Is(err, engine.ErrTimeout); got != tc.wantTimeout {
				t.Fatalf("errors.Is(err, ErrTimeout) = %v, want %v (err = %v)", got, tc.wantTimeout, err)
			}
			if got := errors.Is(err, engine.ErrGrammar); got != tc.wantGrammar {
				t.Fatalf("errors.Is(err, ErrGrammar) = %v, want %v (err = %v)", got, tc.wantGrammar, err)
			}
		})
	}
}
