package bible

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"

	songs "github.com/pfsantosdasilva/live-service-screen/internal/library"
)

// MaxReferenceLen bounds a typed reference, in bytes.
const MaxReferenceLen = 100

var (
	// ErrReference means the text is not written as a passage.
	ErrReference = errors.New("bible: not a reference")
	// ErrBackwards means a range ends before it starts.
	ErrBackwards = errors.New("bible: range goes backwards")
	// ErrChapters means a range goes over more than one chapter.
	ErrChapters = errors.New("bible: range over chapters")
)

// Reference is a passage inside one chapter. First and Last are always set: a
// whole chapter goes from verse 1 to its last one.
type Reference struct {
	Code    string
	Chapter int
	First   int
	Last    int
}

// Names and usual Brazilian abbreviations, folded and without spaces. The full
// name of each book is added from the text itself. "jo" is João: Jó needs its
// accent, or is written "job".
var aliases = map[string]string{
	"GEN": "gn gen", "EXO": "ex exo", "LEV": "lv lev", "NUM": "nm num", "DEU": "dt deut", "JOS": "js jos",
	"JDG": "jz juiz", "RUT": "rt", "1SA": "1sm 1sam", "2SA": "2sm 2sam", "1KI": "1rs", "2KI": "2rs",
	"1CH": "1cr 1cron", "2CH": "2cr 2cron", "EZR": "ed esd", "NEH": "ne nee", "EST": "et est", "JOB": "job",
	"PSA": "sl sal salmo", "PRO": "pv pr prov", "ECC": "ec ecl",
	"SNG": "ct cant canticos canticodoscanticos cantaresdesalomao", "ISA": "is isa", "JER": "jr jer",
	"LAM": "lm lam lamentacoesdejeremias", "EZK": "ez eze", "DAN": "dn dan", "HOS": "os", "JOL": "jl",
	"AMO": "am", "OBA": "ob obd", "JON": "jn jon", "MIC": "mq miq", "NAM": "na", "HAB": "hc hab", "ZEP": "sf sof",
	"HAG": "ag", "ZEC": "zc zac", "MAL": "ml mal", "MAT": "mt mat", "MRK": "mc mar", "LUK": "lc luc", "JHN": "jo",
	"ACT": "at atosdosapostolos", "ROM": "rm rom", "1CO": "1co 1cor", "2CO": "2co 2cor", "GAL": "gl gal",
	"EPH": "ef efe", "PHP": "fp fl flp", "COL": "cl col", "1TH": "1ts 1tes", "2TH": "2ts 2tes",
	"1TI": "1tm 1tim", "2TI": "2tm 2tim", "TIT": "tt", "PHM": "fm flm", "HEB": "hb heb", "JAS": "tg",
	"1PE": "1pe 1pd", "2PE": "2pe 2pd", "1JN": "1jo", "2JN": "2jo", "3JN": "3jo", "JUD": "jd", "REV": "ap apoc",
}

// names is built on first use, since it needs the text for the full names.
var names = sync.OnceValue(func() map[string]string {
	codes := map[string]string{}
	for _, b := range Books() {
		codes[key(b.Name)] = b.Code
	}
	// After the names: "Jó" folds to "jo", which means João.
	for code, list := range aliases {
		for _, name := range strings.Fields(list) {
			codes[name] = code
		}
	}
	return codes
})

func key(name string) string { return strings.ReplaceAll(songs.Fold(name), " ", "") }

// Groups: book number (digit or roman), name, chapter, verse, end of range and,
// after a range that leaves the chapter, the end's verse.
var referenceForm = regexp.MustCompile(`^(?:([1-9])[ºª]? ?|(i{1,3}) )?` +
	`(\p{L}[\p{L}\p{Mn}]*(?: \p{L}[\p{L}\p{Mn}]*)*)\.? ?` +
	`([0-9]{1,4})(?: ?[:.] ?([0-9]{1,4}))?(?: ?[-–—] ?([0-9]{1,4})( ?[:.] ?[0-9]{1,4})?)?$`)

// Parse reads a passage as people write it in Portuguese, such as
// "João 3:16", "1 Co 13:4-7" or "Sl 23". The passage it returns exists and has
// text.
func Parse(s string) (Reference, error) {
	if len(s) > MaxReferenceLen {
		return Reference{}, ErrReference
	}
	m := referenceForm.FindStringSubmatch(strings.Join(strings.Fields(strings.ToLower(s)), " "))
	if m == nil {
		return Reference{}, ErrReference
	}
	number, name := m[1], m[3]
	if m[2] != "" {
		number = strconv.Itoa(len(m[2]))
	}
	code, ok := names()[number+key(name)]
	// The accent is all that tells Jó from the abbreviation of João. Some
	// keyboards send it as a separate mark.
	if number == "" && (name == "jó" || name == "jo\u0301") {
		code, ok = "JOB", true
	}
	if !ok {
		return Reference{}, ErrBook
	}
	b, err := Find(code)
	if err != nil {
		return Reference{}, err
	}
	if m[7] != "" {
		return Reference{}, ErrChapters
	}
	// Atoi cannot fail on up to four digits; an absent group gives zero.
	n := func(i int) int { v, _ := strconv.Atoi(m[i]); return v }
	r := Reference{Code: code, Chapter: n(4)}
	verse := m[5] != ""
	switch {
	case verse:
		r.First = n(5)
	case b.Chapters == 1:
		// A book of one chapter is cited by the verse alone.
		r.Chapter, r.First = 1, n(4)
	case m[6] != "":
		return Reference{}, ErrChapters
	}
	count, err := VerseCount(code, r.Chapter)
	if err != nil {
		return Reference{}, ErrChapter
	}
	switch {
	case !verse && b.Chapters > 1:
		r.First, r.Last = 1, count
	case m[6] != "":
		r.Last = n(6)
	default:
		r.Last = r.First
	}
	if r.First < 1 || r.First > count || r.Last > count {
		return Reference{}, ErrVerse
	}
	if r.Last < r.First {
		return Reference{}, ErrBackwards
	}
	if _, err := Range(code, r.Chapter, r.First, r.Last); err != nil {
		return Reference{}, err
	}
	return r, nil
}

// String is the canonical form, which Parse reads back to the same value. It is
// empty for a book that does not exist.
func (r Reference) String() string {
	b, err := Find(r.Code)
	if err != nil {
		return ""
	}
	count, _ := VerseCount(r.Code, r.Chapter)
	if b.Chapters > 1 && r.First == 1 && r.Last == count {
		return fmt.Sprintf("%s %d", title(b), r.Chapter)
	}
	s := verseName(b, r.Chapter, r.First)
	if r.Last > r.First {
		s += "-" + strconv.Itoa(r.Last)
	}
	return s
}

// title is how one passage of a book is called: a single psalm is a "Salmo".
func title(b Book) string {
	if b.Code == "PSA" {
		return "Salmo"
	}
	return b.Name
}

func verseName(b Book, chapter, verse int) string {
	if b.Chapters == 1 {
		return fmt.Sprintf("%s %d", title(b), verse)
	}
	return fmt.Sprintf("%s %d:%d", title(b), chapter, verse)
}
