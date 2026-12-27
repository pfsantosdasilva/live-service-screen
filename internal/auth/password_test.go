package auth

import (
	"strings"
	"testing"
)

var cheap = Params{Memory: 8, Time: 1, Threads: 1}

func TestHashFormat(t *testing.T) {
	password := strings.Repeat("x", 12)
	hash := hashPassword(DefaultParams, password)
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatalf("hash = %q", hash)
	}
	h, err := parsePHC(hash)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.salt) != 16 || len(h.key) != 32 || h.String() != hash {
		t.Fatalf("salt %d, key %d, written again as %q", len(h.salt), len(h.key), h)
	}
	if !h.matches(password) || h.matches(strings.Repeat("y", 12)) {
		t.Fatal("wrong match result")
	}
	first, second := hashPassword(cheap, password), hashPassword(cheap, password)
	if first == second {
		t.Fatal("the salt is not random")
	}
}

func TestBadHashes(t *testing.T) {
	good := hashPassword(cheap, strings.Repeat("x", 12))
	if _, err := parsePHC(good); err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(good, "$")
	with := func(i int, v string) string {
		changed := append([]string(nil), parts...)
		changed[i] = v
		return strings.Join(changed, "$")
	}
	tests := []string{
		"", "plain", good + "$", "x" + good,
		with(1, "argon2i"), with(2, "v=16"),
		with(3, "m=8,t=1"), with(3, "t=1,m=8,p=1"), with(3, "m=8,t=1,p=1,x=1"),
		with(3, "m=7,t=1,p=1"), with(3, "m=16,t=1,p=4"), with(3, "m=65537,t=1,p=1"), with(3, "m=4294967295,t=1,p=1"),
		with(3, "m=8,t=0,p=1"), with(3, "m=8,t=11,p=1"), with(3, "m=8,t=1,p=0"), with(3, "m=40,t=1,p=5"),
		with(3, "m=08,t=1,p=1"), with(3, "m=+8,t=1,p=1"), with(3, "m=8,t=-1,p=1"),
		with(4, ""), with(4, "AAAA"), with(4, parts[4]+"="), with(4, parts[4]+"\n"), with(4, strings.Repeat("A", 200)),
		with(5, ""), with(5, "AAAA"), with(5, "!"+parts[5][1:]),
	}
	for _, s := range tests {
		if _, err := parsePHC(s); err == nil {
			t.Errorf("parsePHC(%q) accepted it", s)
		}
	}
}
