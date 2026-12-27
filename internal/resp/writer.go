package resp

import (
	"bufio"
	"io"
	"strconv"
	"strings"
)

// Writer encodes replies and commands into a buffer. Nothing is guaranteed to
// be sent before Flush, which also reports the first write error. It is not
// safe for concurrent use and does not enforce the reader's Limits.
type Writer struct{ bw *bufio.Writer }

// NewWriter returns a Writer on w.
func NewWriter(w io.Writer) *Writer { return &Writer{bw: bufio.NewWriter(w)} }

// CR or LF inside a one-line reply would let its content forge further replies.
// They are replaced, not rejected, so an error reply can always be sent.
var oneLine = strings.NewReplacer("\r", " ", "\n", " ")

// WriteSimpleString writes s as a simple string, with CR and LF turned into
// spaces.
func (w *Writer) WriteSimpleString(s string) { w.line('+', oneLine.Replace(s)) }

// WriteError writes msg as an error reply, with CR and LF turned into spaces.
func (w *Writer) WriteError(msg string) { w.line('-', oneLine.Replace(msg)) }

// WriteInteger writes n.
func (w *Writer) WriteInteger(n int64) { w.line(':', strconv.FormatInt(n, 10)) }

// WriteBulk writes b as a bulk string. A nil b is the empty string; use
// WriteNull for a missing value.
func (w *Writer) WriteBulk(b []byte) {
	w.line('$', strconv.Itoa(len(b)))
	_, _ = w.bw.Write(b) // bufio keeps the error for Flush
	_, _ = w.bw.WriteString("\r\n")
}

// WriteNull writes the null bulk string.
func (w *Writer) WriteNull() { w.line('$', "-1") }

// WriteArrayHeader starts an array; the caller then writes its n elements.
func (w *Writer) WriteArrayHeader(n int) { w.line('*', strconv.Itoa(n)) }

// WriteCommand writes args as an array of bulk strings.
func (w *Writer) WriteCommand(args ...[]byte) {
	w.WriteArrayHeader(len(args))
	for _, a := range args {
		w.WriteBulk(a)
	}
}

// Flush sends what is buffered.
func (w *Writer) Flush() error { return w.bw.Flush() }

func (w *Writer) line(kind byte, s string) {
	_ = w.bw.WriteByte(kind) // bufio keeps the error for Flush
	_, _ = w.bw.WriteString(s)
	_, _ = w.bw.WriteString("\r\n")
}
