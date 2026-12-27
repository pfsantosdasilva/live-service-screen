package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Params sets the cost of the Argon2id hash.
type Params struct {
	Memory  uint32 // KiB
	Time    uint32
	Threads uint8
}

// DefaultParams fits the small container: 19 MiB for each hash.
var DefaultParams = Params{Memory: 19 * 1024, Time: 2, Threads: 1}

const (
	saltLen = 16
	keyLen  = 32

	// Bounds on a stored hash, so that a bad one cannot ask for all the memory
	// or time of the server.
	maxMemory  = 64 * 1024
	maxTime    = 10
	maxThreads = 4
	minSalt    = 8
	minKey     = 16
	maxField   = 64 // longest salt or key, in bytes
)

var errBadHash = errors.New("stored password hash is not valid")

var b64 = base64.RawStdEncoding.Strict()

type phc struct {
	params    Params
	salt, key []byte
}

func (h phc) String() string {
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version,
		h.params.Memory, h.params.Time, h.params.Threads, b64.EncodeToString(h.salt), b64.EncodeToString(h.key))
}

func (p Params) derive(password string, salt []byte, length int) []byte {
	return argon2.IDKey([]byte(password), salt, p.Time, p.Memory, p.Threads, uint32(length)) //nolint:gosec // at most maxField
}

func hashPassword(p Params, password string) string {
	salt := make([]byte, saltLen)
	_, _ = rand.Read(salt) // never fails
	return phc{params: p, salt: salt, key: p.derive(password, salt, keyLen)}.String()
}

func (h phc) matches(password string) bool {
	return subtle.ConstantTimeCompare(h.params.derive(password, h.salt, len(h.key)), h.key) == 1
}

// parsePHC accepts only what String writes, within the bounds above.
func parsePHC(s string) (phc, error) {
	parts := strings.Split(s, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v="+strconv.Itoa(argon2.Version) {
		return phc{}, errBadHash
	}
	costs := strings.Split(parts[3], ",")
	if len(costs) != 3 {
		return phc{}, errBadHash
	}
	threads, okP := number(costs[2], "p=", 1, maxThreads)
	// Argon2 needs 8 KiB for each thread.
	memory, okM := number(costs[0], "m=", 8*max(threads, 1), maxMemory)
	time, okT := number(costs[1], "t=", 1, maxTime)
	salt, okS := field(parts[4], minSalt)
	key, okK := field(parts[5], minKey)
	if !okM || !okT || !okP || !okS || !okK {
		return phc{}, errBadHash
	}
	return phc{params: Params{Memory: memory, Time: time, Threads: uint8(threads)}, salt: salt, key: key}, nil //nolint:gosec // at most maxThreads
}

// number reads prefix followed by a plain decimal between low and high.
func number(s, prefix string, low, high uint32) (uint32, bool) {
	digits, ok := strings.CutPrefix(s, prefix)
	n, err := strconv.ParseUint(digits, 10, 32)
	if !ok || err != nil || strconv.FormatUint(n, 10) != digits || n < uint64(low) || n > uint64(high) {
		return 0, false
	}
	return uint32(n), true
}

func field(s string, low int) ([]byte, bool) {
	// The decoder skips line breaks, which String never writes.
	if strings.ContainsAny(s, "\r\n") || len(s) > b64.EncodedLen(maxField) {
		return nil, false
	}
	b, err := b64.DecodeString(s)
	return b, err == nil && len(b) >= low
}
