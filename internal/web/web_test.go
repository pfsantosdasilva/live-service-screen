package web

import (
	"bytes"
	"html"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/pfsantosdasilva/live-service-screen/internal/bible"
)

// The pages promise no request to another site and no inline script or style,
// which their policy would block.
func TestFilesKeepThePolicy(t *testing.T) {
	banned := regexp.MustCompile(`(?i)https?://|innerHTML|<style|\sstyle=|<script>|\son[a-z]+=`)
	for _, files := range []map[string]file{pages, assets} {
		for name, f := range files {
			if f.contentType == "" {
				t.Errorf("%s: no content type", name)
			}
			body := f.body
			if name == "home.html" {
				// The one link to another site: where the members' app is downloaded.
				body = bytes.Replace(body, []byte(`href="`+downloadURL+`"`), nil, 1)
			}
			if name == "cultos.html" {
				// The credit names the site of the text, as plain words.
				credit := []byte(html.EscapeString(bible.Credit))
				if !bytes.Contains(body, credit) {
					t.Errorf("%s: no credit for the Bible text", name)
				}
				body = bytes.Replace(body, credit, nil, 1)
			}
			if found := banned.Find(body); found != nil {
				t.Errorf("%s contains %q", name, found)
			}
		}
	}
}

// The page tells each refusal of a passage in its own words, by these.
func TestPageKnowsEveryPassageRefusal(t *testing.T) {
	script := assets["cultos.js"].body
	for _, err := range []error{
		bible.ErrReference, bible.ErrBook, bible.ErrChapter, bible.ErrVerse,
		bible.ErrBackwards, bible.ErrChapters, bible.ErrNoText, bible.ErrTooLong,
	} {
		known := false
		for _, m := range regexp.MustCompile(`\["([a-z ]+)", "`).FindAllSubmatch(script, -1) {
			known = known || strings.Contains(bible.Reason(err), string(m[1]))
		}
		if !known {
			t.Errorf("cultos.js has no words for %q", bible.Reason(err))
		}
	}
}

func TestEveryReferencedAssetExists(t *testing.T) {
	reference := regexp.MustCompile(`"/assets/([^"]+)"`)
	for name, f := range pages {
		for _, m := range reference.FindAllSubmatch(f.body, -1) {
			if _, ok := assets[string(m[1])]; !ok {
				t.Errorf("%s: missing asset %s", name, m[1])
			}
		}
	}
}

func TestUnknownPagePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("no panic")
		}
	}()
	Page("nope.html").ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
}
