// Package text indexes the lines of a source text.
package text

import "bytes"

var bom = []byte("\xef\xbb\xbf")

// Lines indexes the lines of a text. Lines end at LF and a CR before the LF is
// not part of the line. A lone CR is content. The last line counts without a
// trailing newline.
type Lines struct {
	data   []byte
	starts []int
}

// NewLines indexes data, which may start with a UTF-8 byte order mark.
func NewLines(data []byte) Lines {
	data = bytes.TrimPrefix(data, bom)
	l := Lines{data: data}
	if len(data) == 0 {
		return l
	}
	l.starts = append(l.starts, 0)
	for i, b := range data {
		if b == '\n' && i+1 < len(data) {
			l.starts = append(l.starts, i+1)
		}
	}
	return l
}

// Line returns line n, counted from 1, without its line end.
func (l Lines) Line(n int) ([]byte, bool) {
	if n < 1 || n > len(l.starts) {
		return nil, false
	}
	end := len(l.data)
	if n < len(l.starts) {
		end = l.starts[n]
	}
	line := bytes.TrimSuffix(l.data[l.starts[n-1]:end], []byte{'\n'})
	return bytes.TrimSuffix(line, []byte{'\r'}), true
}
