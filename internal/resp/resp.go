// Package resp is the wire protocol of our own KV and pub/sub server: a
// subset of RESP2, so that redis-like tooling and plain nc can talk to it.
//
// After any ErrProtocol the stream position is unknown: the connection must be
// closed, never read again. The same applies to I/O errors.
package resp

import "errors"

// ErrProtocol matches, through errors.Is, every error caused by bytes that
// break the protocol or a limit, as opposed to I/O failures.
var ErrProtocol = errors.New("resp: protocol error")

// ProtocolError says what the peer did wrong. Msg never echoes peer input, so
// it is safe to send back in an error reply.
type ProtocolError struct{ Msg string }

func (e *ProtocolError) Error() string { return ErrProtocol.Error() + ": " + e.Msg }

// Is makes errors.Is(err, ErrProtocol) true.
func (e *ProtocolError) Is(target error) bool { return target == ErrProtocol }

func protocolError(msg string) error { return &ProtocolError{Msg: msg} }

// Default limits. They are small on purpose: they cap what one unauthenticated
// connection can make the server hold in memory.
const (
	DefaultMaxArgs        = 16
	DefaultMaxBulkLen     = 64 << 10
	DefaultMaxInlineLen   = 4 << 10
	DefaultMaxCommandSize = 256 << 10
	DefaultMaxArrayLen    = 1024
	DefaultMaxDepth       = 8

	// maxBlankLines stops a peer that sends only newlines from keeping one
	// ReadCommand call busy forever.
	maxBlankLines = 64
)

// Limits bounds what a Reader accepts. A field that is zero or negative takes
// its default.
type Limits struct {
	MaxArgs    int // arguments in a command, name included
	MaxBulkLen int // bytes in one bulk string or command argument
	// MaxInlineLen bounds any line without its terminator: inline commands,
	// headers, simple strings and errors.
	MaxInlineLen int
	// MaxCommandSize bounds the argument bytes of one command, and the line and
	// bulk bytes of one whole reply.
	MaxCommandSize int
	MaxArrayLen    int // elements in one reply array
	MaxDepth       int // nesting of reply arrays
}

func (l Limits) withDefaults() Limits {
	set := func(v *int, def int) {
		if *v <= 0 {
			*v = def
		}
	}
	set(&l.MaxArgs, DefaultMaxArgs)
	set(&l.MaxBulkLen, DefaultMaxBulkLen)
	set(&l.MaxInlineLen, DefaultMaxInlineLen)
	set(&l.MaxCommandSize, DefaultMaxCommandSize)
	set(&l.MaxArrayLen, DefaultMaxArrayLen)
	set(&l.MaxDepth, DefaultMaxDepth)
	return l
}

// Kind is the type of a reply Value.
type Kind uint8

// Reply kinds. The zero Kind is invalid, so a zero Value is never mistaken for
// a real reply.
const (
	SimpleString Kind = iota + 1
	Error
	Integer
	BulkString
	Null // the null bulk string
	Array
)

// Value is one reply.
type Value struct {
	Kind  Kind
	Str   []byte // SimpleString, Error, BulkString
	Int   int64  // Integer
	Array []Value
}
