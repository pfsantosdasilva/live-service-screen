package resp

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
)

// Reader decodes commands (server side) or replies (client side). Everything it
// returns is a copy that stays valid after later reads. It is not safe for
// concurrent use.
type Reader struct {
	br     *bufio.Reader
	limits Limits
}

// NewReader returns a Reader on r. The zero Limits means the defaults.
func NewReader(r io.Reader, limits Limits) *Reader {
	return &Reader{br: bufio.NewReader(r), limits: limits.withDefaults()}
}

// ReadCommand returns the next command, name first, sent either as an array of
// bulk strings or as an inline line of words. It returns io.EOF when the stream
// ends between commands and io.ErrUnexpectedEOF when it ends inside one.
func (r *Reader) ReadCommand() ([][]byte, error) {
	for range maxBlankLines + 1 {
		first, err := r.peek()
		if err != nil {
			return nil, err
		}
		if first == '*' {
			return r.readArrayCommand()
		}
		args, err := r.readInlineCommand()
		if err != nil || len(args) > 0 {
			return args, err
		}
	}
	return nil, protocolError("too many empty lines")
}

func (r *Reader) readInlineCommand() ([][]byte, error) {
	line, err := r.readLine()
	if err != nil {
		return nil, err
	}
	words := bytes.FieldsFunc(line, func(c rune) bool { return c == ' ' || c == '\t' })
	if len(words) > r.limits.MaxArgs {
		return nil, protocolError("too many arguments")
	}
	size := 0
	for i, w := range words {
		size += len(w)
		if len(w) > r.limits.MaxBulkLen || size > r.limits.MaxCommandSize {
			return nil, protocolError("command too large")
		}
		words[i] = bytes.Clone(w) // so appending to one cannot overwrite the next
	}
	return words, nil
}

func (r *Reader) readArrayCommand() ([][]byte, error) {
	line, err := r.readCRLFLine()
	if err != nil {
		return nil, err
	}
	n, err := parseLength(line[1:], r.limits.MaxArgs)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, protocolError("empty command")
	}
	args := make([][]byte, 0, n)
	budget := r.limits.MaxCommandSize
	for range n {
		header, err := r.readCRLFLine()
		if err != nil {
			return nil, err
		}
		if len(header) == 0 || header[0] != '$' {
			return nil, protocolError("expected a bulk string")
		}
		size, err := parseLength(header[1:], min(r.limits.MaxBulkLen, budget))
		if err != nil {
			return nil, err
		}
		budget -= size
		arg, err := r.readBulk(size)
		if err != nil {
			return nil, err
		}
		args = append(args, arg)
	}
	return args, nil
}

// ReadReply returns the next reply, with the same EOF rules as ReadCommand.
func (r *Reader) ReadReply() (Value, error) {
	if _, err := r.peek(); err != nil {
		return Value{}, err
	}
	budget := r.limits.MaxCommandSize
	return r.readValue(0, &budget)
}

// readValue recurses at most MaxDepth times. budget is shared by the whole
// reply, so many small elements cannot add up past the size limit.
func (r *Reader) readValue(depth int, budget *int) (Value, error) {
	line, err := r.readCRLFLine()
	if err != nil {
		return Value{}, err
	}
	if len(line) == 0 {
		return Value{}, protocolError("empty reply line")
	}
	if *budget -= len(line); *budget < 0 {
		return Value{}, protocolError("reply too large")
	}
	kind, rest := line[0], line[1:]
	switch kind {
	case '+':
		return Value{Kind: SimpleString, Str: rest}, nil
	case '-':
		return Value{Kind: Error, Str: rest}, nil
	case ':':
		n, err := strconv.ParseInt(string(rest), 10, 64)
		if err != nil || rest[0] == '+' {
			return Value{}, protocolError("bad integer")
		}
		return Value{Kind: Integer, Int: n}, nil
	case '$':
		if string(rest) == "-1" {
			return Value{Kind: Null}, nil
		}
		size, err := parseLength(rest, min(r.limits.MaxBulkLen, *budget))
		if err != nil {
			return Value{}, err
		}
		*budget -= size
		b, err := r.readBulk(size)
		if err != nil {
			return Value{}, err
		}
		return Value{Kind: BulkString, Str: b}, nil
	case '*':
		if depth >= r.limits.MaxDepth {
			return Value{}, protocolError("reply nested too deeply")
		}
		n, err := parseLength(rest, r.limits.MaxArrayLen)
		if err != nil {
			return Value{}, err
		}
		v := Value{Kind: Array}
		// Grown by append: the declared count is not worth trusting with memory.
		for range n {
			item, err := r.readValue(depth+1, budget)
			if err != nil {
				return Value{}, err
			}
			v.Array = append(v.Array, item)
		}
		return v, nil
	default:
		return Value{}, protocolError("unknown reply type")
	}
}

// peek is only called between messages, the one place where EOF is clean.
func (r *Reader) peek() (byte, error) {
	b, err := r.br.Peek(1)
	if err != nil {
		if errors.Is(err, io.EOF) {
			return 0, io.EOF
		}
		return 0, fmt.Errorf("resp: read: %w", err)
	}
	return b[0], nil
}

// midMessage converts an error met after a message has started.
func midMessage(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return io.ErrUnexpectedEOF
	}
	return fmt.Errorf("resp: read: %w", err)
}

// rawLine returns a copy of the next line including its '\n', giving up as soon
// as it cannot fit the limit any more.
func (r *Reader) rawLine() ([]byte, error) {
	var line []byte
	for {
		chunk, err := r.br.ReadSlice('\n')
		// The 2 leaves room for "\r\n"; the exact check is done by the callers.
		if len(line)+len(chunk)-2 > r.limits.MaxInlineLen {
			return nil, protocolError("line too long")
		}
		line = append(line, chunk...)
		if err == nil {
			return line, nil
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return nil, midMessage(err)
		}
	}
}

// readLine accepts "\n" or "\r\n", for people typing into nc.
func (r *Reader) readLine() ([]byte, error) {
	line, err := r.rawLine()
	if err != nil {
		return nil, err
	}
	line = bytes.TrimSuffix(line[:len(line)-1], []byte("\r"))
	if len(line) > r.limits.MaxInlineLen {
		return nil, protocolError("line too long")
	}
	return line, nil
}

// readCRLFLine is the strict form used for framed data.
func (r *Reader) readCRLFLine() ([]byte, error) {
	line, err := r.rawLine()
	if err != nil {
		return nil, err
	}
	line, ok := bytes.CutSuffix(line, []byte("\r\n"))
	if !ok || bytes.IndexByte(line, '\r') >= 0 {
		return nil, protocolError("bad line ending")
	}
	if len(line) > r.limits.MaxInlineLen {
		return nil, protocolError("line too long")
	}
	return line, nil
}

// readBulk allocates size bytes, so size must already be checked against the
// limits.
func (r *Reader) readBulk(size int) ([]byte, error) {
	b := make([]byte, size)
	if _, err := io.ReadFull(r.br, b); err != nil {
		return nil, midMessage(err)
	}
	var end [2]byte
	if _, err := io.ReadFull(r.br, end[:]); err != nil {
		return nil, midMessage(err)
	}
	if end != [2]byte{'\r', '\n'} {
		return nil, protocolError("bulk string not terminated")
	}
	return b, nil
}

// parseLength accepts plain digits only and stops before the value can pass
// limit, so it cannot overflow.
func parseLength(digits []byte, limit int) (int, error) {
	if len(digits) == 0 {
		return 0, protocolError("missing length")
	}
	n := 0
	for _, c := range digits {
		if c < '0' || c > '9' {
			return 0, protocolError("bad length")
		}
		d := int(c - '0')
		if n > limit/10 || n*10 > limit-d {
			return 0, protocolError("length over limit")
		}
		n = n*10 + d
	}
	return n, nil
}
