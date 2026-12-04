package extract

import (
	"bytes"
	"strings"

	"github.com/scoutbin/syntax/symbols"
)

// goBuild reads the build constraint of a Go file as the go command does: from
// the run of line comments and blank lines at the top, up to its last blank
// line. A //go:build line wins over // +build lines.
func goBuild(src []byte) symbols.Build {
	end, pos := 0, 0
	for pos < len(src) {
		line, _, _ := bytes.Cut(src[pos:], []byte("\n"))
		next := min(pos+len(line)+1, len(src))
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			end = next
		} else if !bytes.HasPrefix(trimmed, []byte("//")) {
			break
		}
		pos = next
	}
	header := src[:end]
	var legacy, goBuilt []string
	for len(header) > 0 {
		line, rest, _ := bytes.Cut(header, []byte("\n"))
		header = rest
		text := string(bytes.TrimSpace(line))
		switch {
		case len(text) > 10 && text[:10] == "//go:build" && (text[10] == ' ' || text[10] == '\t'):
			goBuilt = append(goBuilt, strings.TrimSpace(text[10:]))
		case strings.HasPrefix(text, "//") && strings.HasPrefix(strings.TrimSpace(text[2:]), "+build"):
			legacy = append(legacy, strings.Join(strings.Fields(text[2:]), " "))
		}
	}
	switch {
	case len(goBuilt) > 0:
		return buildOf(goBuilt[0] == "ignore")
	case len(legacy) > 0:
		return buildOf(len(legacy) == 1 && legacy[0] == "+build ignore")
	}
	return symbols.BuildAll
}

func buildOf(ignored bool) symbols.Build {
	if ignored {
		return symbols.BuildIgnored
	}
	return symbols.BuildTagged
}
