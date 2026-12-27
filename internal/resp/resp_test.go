package resp

import (
	"bytes"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
)

var small = Limits{MaxArgs: 3, MaxBulkLen: 8, MaxInlineLen: 16, MaxCommandSize: 12, MaxArrayLen: 3, MaxDepth: 2}

func cmd(words ...string) [][]byte {
	out := make([][]byte, len(words))
	for i, w := range words {
		out[i] = []byte(w)
	}
	return out
}

// readAll returns every command up to the first error.
func readAll(r io.Reader, l Limits) (got [][][]byte, err error) {
	rd := NewReader(r, l)
	for {
		c, err := rd.ReadCommand()
		if err != nil {
			return got, err
		}
		got = append(got, c)
	}
}

func TestReadCommand(t *testing.T) {
	tests := []struct {
		name, in string
		want     [][][]byte
		err      error // io.EOF means the whole input was accepted
	}{
		{"empty stream", "", nil, io.EOF},
		{"array", "*2\r\n$3\r\nGET\r\n$1\r\nk\r\n", [][][]byte{cmd("GET", "k")}, io.EOF},
		{"binary safe", "*2\r\n$1\r\nA\r\n$4\r\n\r\n\x00*\r\n", [][][]byte{cmd("A", "\r\n\x00*")}, io.EOF},
		{"empty argument", "*1\r\n$0\r\n\r\n", [][][]byte{cmd("")}, io.EOF},
		{"inline", "  SET\tk  v \r\nPING\n", [][][]byte{cmd("SET", "k", "v"), cmd("PING")}, io.EOF},
		{"pipelined mixed", "PING\r\n*1\r\n$4\r\nPING\r\nPING\n", [][][]byte{cmd("PING"), cmd("PING"), cmd("PING")}, io.EOF},
		{"blank lines", "\r\n \n\t\r\nPING\n\n", [][][]byte{cmd("PING")}, io.EOF},
		{"blank lines at limit", strings.Repeat("\n", maxBlankLines) + "PING\n", [][][]byte{cmd("PING")}, io.EOF},
		{"blank lines over limit", strings.Repeat("\n", maxBlankLines+1) + "PING\n", nil, ErrProtocol},

		{"args at limit", "a b c\n*3\r\n$1\r\na\r\n$1\r\nb\r\n$1\r\nc\r\n", [][][]byte{cmd("a", "b", "c"), cmd("a", "b", "c")}, io.EOF},
		{"array args over limit", "*4\r\n", nil, ErrProtocol},
		{"inline args over limit", "a b c d\n", nil, ErrProtocol},
		{"bulk at limit", "*1\r\n$8\r\n12345678\r\n", [][][]byte{cmd("12345678")}, io.EOF},
		{"bulk over limit", "*1\r\n$9\r\n", nil, ErrProtocol},
		{"inline word at limit", "12345678\n", [][][]byte{cmd("12345678")}, io.EOF},
		{"inline word over limit", "123456789\n", nil, ErrProtocol},
		{"inline line at limit", "a" + strings.Repeat(" ", 14) + "b\r\n", [][][]byte{cmd("a", "b")}, io.EOF},
		{"inline line over limit", "a" + strings.Repeat(" ", 15) + "b\n", nil, ErrProtocol},
		{"endless line", strings.Repeat("x", 10000), nil, ErrProtocol},
		{"size at limit", "*2\r\n$8\r\n12345678\r\n$4\r\n1234\r\n123456 123456\n", [][][]byte{cmd("12345678", "1234"), cmd("123456", "123456")}, io.EOF},
		{"array size over limit", "*2\r\n$8\r\n12345678\r\n$5\r\n", nil, ErrProtocol},
		{"inline size over limit", "1234567 123456\n", nil, ErrProtocol},

		{"empty array", "*0\r\n", nil, ErrProtocol},
		{"null array", "*-1\r\n", nil, ErrProtocol},
		{"negative bulk", "*1\r\n$-1\r\n", nil, ErrProtocol},
		{"signed count", "*+1\r\n", nil, ErrProtocol},
		{"signed bulk", "*1\r\n$+1\r\n", nil, ErrProtocol},
		{"garbage count", "*x1\r\n", nil, ErrProtocol},
		{"space before count", "* 1\r\n", nil, ErrProtocol},
		{"missing count", "*\r\n", nil, ErrProtocol},
		{"overflow count", "*99999999999999999999\r\n", nil, ErrProtocol},
		{"overflow bulk", "*1\r\n$18446744073709551617\r\n", nil, ErrProtocol},
		{"not a bulk", "*1\r\n:1\r\n", nil, ErrProtocol},
		{"bare LF header", "*1\n", nil, ErrProtocol},
		{"bulk longer than declared", "*1\r\n$1\r\nab\r\n", nil, ErrProtocol},

		{"cut inline", "PING", nil, io.ErrUnexpectedEOF},
		{"cut header", "*1\r", nil, io.ErrUnexpectedEOF},
		{"cut after count", "*1\r\n", nil, io.ErrUnexpectedEOF},
		{"cut before body", "*1\r\n$4\r\n", nil, io.ErrUnexpectedEOF},
		{"cut body", "*1\r\n$4\r\nPI", nil, io.ErrUnexpectedEOF},
		{"cut terminator", "*1\r\n$4\r\nPING", nil, io.ErrUnexpectedEOF},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			readers := map[string]io.Reader{
				"whole":    strings.NewReader(tt.in),
				"one byte": iotest.OneByteReader(strings.NewReader(tt.in)),
			}
			for mode, r := range readers {
				got, err := readAll(r, small)
				if !errors.Is(err, tt.err) {
					t.Errorf("%s: error = %v, want %v", mode, err, tt.err)
				}
				if !reflect.DeepEqual(got, tt.want) {
					t.Errorf("%s: commands = %q, want %q", mode, got, tt.want)
				}
			}
		})
	}
}

func TestDefaultLimits(t *testing.T) {
	got := NewReader(nil, Limits{MaxArgs: -1}).limits
	want := Limits{16, 64 << 10, 4 << 10, 256 << 10, 1024, 8}
	if got != want {
		t.Errorf("limits = %+v, want %+v", got, want)
	}
}

// Longer than bufio's buffer, so the line arrives in several chunks.
func TestLineLongerThanBuffer(t *testing.T) {
	word := strings.Repeat("x", 9000)
	got, err := readAll(strings.NewReader(word+"\n"), Limits{MaxInlineLen: 9000})
	if !errors.Is(err, io.EOF) || !reflect.DeepEqual(got, [][][]byte{cmd(word)}) {
		t.Errorf("got %d commands, error %v", len(got), err)
	}
}

func TestIOErrorIsNotProtocolError(t *testing.T) {
	broken := errors.New("broken pipe")
	for _, prefix := range []string{"", "PI", "*1\r\n$4\r\n"} {
		r := io.MultiReader(strings.NewReader(prefix), iotest.ErrReader(broken))
		_, err := NewReader(r, Limits{}).ReadCommand()
		if !errors.Is(err, broken) || errors.Is(err, ErrProtocol) {
			t.Errorf("after %q: error = %v", prefix, err)
		}
	}
	_, err := NewReader(strings.NewReader("*x\r\n"), Limits{}).ReadCommand()
	var pe *ProtocolError
	if !errors.As(err, &pe) {
		t.Errorf("error %v is not a *ProtocolError", err)
	}
}

func TestReadReply(t *testing.T) {
	str := func(k Kind, s string) Value { return Value{Kind: k, Str: []byte(s)} }
	arr := func(v ...Value) Value { return Value{Kind: Array, Array: v} }
	tests := []struct {
		name, in string
		want     Value
		err      error
	}{
		{"simple", "+OK\r\n", str(SimpleString, "OK"), nil},
		{"error", "-ERR no\r\n", str(Error, "ERR no"), nil},
		{"integer", ":-42\r\n", Value{Kind: Integer, Int: -42}, nil},
		{"bulk", "$4\r\na\r\nb\r\n", str(BulkString, "a\r\nb"), nil},
		{"null", "$-1\r\n", Value{Kind: Null}, nil},
		{"empty array", "*0\r\n", arr(), nil},
		{"message", "*3\r\n+msg\r\n$1\r\nc\r\n:1\r\n", arr(str(SimpleString, "msg"), str(BulkString, "c"), Value{Kind: Integer, Int: 1}), nil},
		{"depth at limit", "*1\r\n*1\r\n+a\r\n", arr(arr(str(SimpleString, "a"))), nil},
		{"depth over limit", "*1\r\n*1\r\n*0\r\n", Value{}, ErrProtocol},
		{"array over limit", "*4\r\n", Value{}, ErrProtocol},
		{"bulk over limit", "$9\r\n", Value{}, ErrProtocol},
		{"size over limit", "*2\r\n+123456\r\n+123456\r\n", Value{}, ErrProtocol},
		{"signed integer", ":+1\r\n", Value{}, ErrProtocol},
		{"overflow integer", ":9223372036854775808\r\n", Value{}, ErrProtocol},
		{"empty integer", ":\r\n", Value{}, ErrProtocol},
		{"null array", "*-1\r\n", Value{}, ErrProtocol},
		{"unknown type", "?\r\n", Value{}, ErrProtocol},
		{"empty line", "\r\n", Value{}, ErrProtocol},
		{"bare CR", "+a\rb\r\n", Value{}, ErrProtocol},
		{"nothing", "", Value{}, io.EOF},
		{"cut line", "+OK", Value{}, io.ErrUnexpectedEOF},
		{"cut array", "*2\r\n+a\r\n", Value{}, io.ErrUnexpectedEOF},
		{"cut bulk", "$4\r\nab", Value{}, io.ErrUnexpectedEOF},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NewReader(iotest.OneByteReader(strings.NewReader(tt.in)), small).ReadReply()
			if !errors.Is(err, tt.err) {
				t.Fatalf("error = %v, want %v", err, tt.err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("value = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestWriterRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	w.WriteSimpleString("a\r\n+forged")
	w.WriteError("ERR\nbad")
	w.WriteInteger(7)
	w.WriteBulk(nil)
	w.WriteNull()
	w.WriteArrayHeader(1)
	w.WriteBulk([]byte("\r\n"))
	w.WriteCommand(cmd("SET", "k", "v w")...)
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}

	r := NewReader(&buf, Limits{})
	want := []Value{
		{Kind: SimpleString, Str: []byte("a  +forged")},
		{Kind: Error, Str: []byte("ERR bad")},
		{Kind: Integer, Int: 7},
		{Kind: BulkString, Str: []byte{}},
		{Kind: Null},
		{Kind: Array, Array: []Value{{Kind: BulkString, Str: []byte("\r\n")}}},
	}
	for _, v := range want {
		got, err := r.ReadReply()
		if err != nil || !reflect.DeepEqual(got, v) {
			t.Fatalf("reply = %+v, %v, want %+v", got, err, v)
		}
	}
	got, err := r.ReadCommand()
	if err != nil || !reflect.DeepEqual(got, cmd("SET", "k", "v w")) {
		t.Fatalf("command = %q, %v", got, err)
	}
}

func TestResultsSurviveLaterReads(t *testing.T) {
	in := "first\n*1\r\n$5\r\nother\r\n+reply\r\n" + strings.Repeat("+zzzzzzzz\r\n", 1000)
	r := NewReader(strings.NewReader(in), Limits{})
	a, _ := r.ReadCommand()
	b, _ := r.ReadCommand()
	v, err := r.ReadReply()
	for err == nil {
		_, err = r.ReadReply()
	}
	if string(a[0]) != "first" || string(b[0]) != "other" || string(v.Str) != "reply" {
		t.Errorf("overwritten: %q %q %q", a, b, v.Str)
	}
}
