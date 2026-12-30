package web

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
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
			if found := banned.Find(body); found != nil {
				t.Errorf("%s contains %q", name, found)
			}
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
