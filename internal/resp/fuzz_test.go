package resp

import (
	"bytes"
	"errors"
	"io"
	"reflect"
	"testing"
)

// Tight limits let the fuzzer reach every boundary with short inputs.
var fuzzLimits = Limits{MaxArgs: 4, MaxBulkLen: 16, MaxInlineLen: 32, MaxCommandSize: 40, MaxArrayLen: 4, MaxDepth: 3}

func allowedError(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, ErrProtocol)
}

func FuzzReadCommand(f *testing.F) {
	for _, s := range []string{
		"*2\r\n$3\r\nGET\r\n$1\r\nk\r\n", "SET k v\r\n\nPING\n", "*1\r\n$99\r\n", "*-1\r\n", "a b c d e\n",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		r := NewReader(bytes.NewReader(in), fuzzLimits)
		for {
			args, err := r.ReadCommand()
			if err != nil {
				if !allowedError(err) {
					t.Fatalf("unexpected error %v", err)
				}
				return
			}
			size := 0
			for _, a := range args {
				size += len(a)
				if len(a) > fuzzLimits.MaxBulkLen {
					t.Fatalf("argument of %d bytes", len(a))
				}
			}
			if len(args) == 0 || len(args) > fuzzLimits.MaxArgs || size > fuzzLimits.MaxCommandSize {
				t.Fatalf("%d arguments, %d bytes", len(args), size)
			}
			var buf bytes.Buffer
			w := NewWriter(&buf)
			w.WriteCommand(args...)
			if err := w.Flush(); err != nil {
				t.Fatal(err)
			}
			again, err := NewReader(&buf, fuzzLimits).ReadCommand()
			if err != nil || !reflect.DeepEqual(again, args) {
				t.Fatalf("round trip of %q: %q, %v", args, again, err)
			}
		}
	})
}

func writeValue(w *Writer, v Value) {
	switch v.Kind {
	case SimpleString:
		w.WriteSimpleString(string(v.Str))
	case Error:
		w.WriteError(string(v.Str))
	case Integer:
		w.WriteInteger(v.Int)
	case BulkString:
		w.WriteBulk(v.Str)
	case Null:
		w.WriteNull()
	case Array:
		w.WriteArrayHeader(len(v.Array))
		for _, item := range v.Array {
			writeValue(w, item)
		}
	}
}

func FuzzReadReply(f *testing.F) {
	for _, s := range []string{
		"+OK\r\n", "-ERR x\r\n", ":-1\r\n", "$-1\r\n", "*2\r\n$1\r\na\r\n*1\r\n:2\r\n", "*1\r\n*1\r\n*1\r\n*1\r\n",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		r := NewReader(bytes.NewReader(in), fuzzLimits)
		for {
			v, err := r.ReadReply()
			if err != nil {
				if !allowedError(err) {
					t.Fatalf("unexpected error %v", err)
				}
				return
			}
			var buf bytes.Buffer
			w := NewWriter(&buf)
			writeValue(w, v)
			if err := w.Flush(); err != nil {
				t.Fatal(err)
			}
			again, err := NewReader(&buf, fuzzLimits).ReadReply()
			if err != nil || !reflect.DeepEqual(again, v) {
				t.Fatalf("round trip of %+v: %+v, %v", v, again, err)
			}
		}
	})
}
