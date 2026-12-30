package library

import (
	"strings"
	"unicode"
)

// The accented letters of Portuguese, and a few from its neighbours. Done here
// so that no dependency is needed.
var accents = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ã", "a", "ä", "a",
	"é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i",
	"ó", "o", "ò", "o", "ô", "o", "õ", "o", "ö", "o",
	"ú", "u", "ù", "u", "û", "u", "ü", "u",
	"ç", "c", "ñ", "n",
)

// plain lowercases s and removes its accents.
func plain(s string) string {
	// Some systems paste an accent as a separate mark after its letter.
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
	return accents.Replace(s)
}

// fold is plain with everything but letters and digits collapsed to one space.
func fold(s string) string {
	return strings.Join(strings.FieldsFunc(plain(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), " ")
}

// Fold is how searches compare text: lowercase, without accents, and with
// everything but letters and digits collapsed to one space.
func Fold(s string) string { return fold(s) }
