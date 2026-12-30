package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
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
			// Compressed image bytes can match by chance.
			if found := banned.Find(f.body); found != nil && f.contentType != "image/png" {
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

type manifest struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	ShortName       string `json:"short_name"`
	Lang            string `json:"lang"`
	StartURL        string `json:"start_url"`
	Scope           string `json:"scope"`
	Display         string `json:"display"`
	ThemeColor      string `json:"theme_color"`
	BackgroundColor string `json:"background_color"`
	Icons           []struct {
		Src     string `json:"src"`
		Sizes   string `json:"sizes"`
		Type    string `json:"type"`
		Purpose string `json:"purpose"`
	} `json:"icons"`
}

func TestManifests(t *testing.T) {
	var scopes []string
	for _, name := range []string{"controle.webmanifest", "culto.webmanifest"} {
		var m manifest
		if err := json.Unmarshal(assets[name].body, &m); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if m.Name == "" || m.ShortName == "" || m.Lang != "pt-BR" || m.Display != "standalone" ||
			m.ThemeColor == "" || m.BackgroundColor == "" || m.ID != m.StartURL || !strings.HasPrefix(m.StartURL, m.Scope) {
			t.Errorf("%s: %+v", name, m)
		}
		scopes = append(scopes, m.Scope)

		var got []string
		for _, icon := range m.Icons {
			got = append(got, icon.Sizes+" "+icon.Purpose)
			file, ok := assets[strings.TrimPrefix(icon.Src, "/assets/")]
			if !ok || icon.Type != "image/png" || file.contentType != icon.Type {
				t.Errorf("%s: icon %s", name, icon.Src)
				continue
			}
			size, err := png.DecodeConfig(bytes.NewReader(file.body))
			if err != nil || fmt.Sprintf("%dx%d", size.Width, size.Height) != icon.Sizes {
				t.Errorf("%s: %s is %dx%d, %v", name, icon.Src, size.Width, size.Height, err)
			}
		}
		if want := "192x192 any,512x512 any,512x512 maskable"; strings.Join(got, ",") != want {
			t.Errorf("%s: icons %q", name, got)
		}
	}
	// A scope is a plain prefix: neither app may hold the other.
	if strings.HasPrefix(scopes[0], scopes[1]) || strings.HasPrefix(scopes[1], scopes[0]) {
		t.Errorf("scopes overlap: %q", scopes)
	}
}

func TestPagesLinkTheirManifest(t *testing.T) {
	link := regexp.MustCompile(`<link rel="manifest"[^>]*>`)
	for name, app := range map[string]string{
		"controle.html": "controle", "musicas.html": "controle", "cultos.html": "controle",
		"follow.html": "culto", "telao.html": "",
	} {
		want := ""
		if app != "" {
			want = `<link rel="manifest" href="/assets/` + app + `.webmanifest" crossorigin="use-credentials">`
		}
		if got := string(bytes.Join(link.FindAll(pages[name].body, -1), nil)); got != want {
			t.Errorf("%s: %q", name, got)
		}
		if !bytes.Contains(pages[name].body, []byte(`<link rel="icon" type="image/png"`)) {
			t.Errorf("%s: no favicon", name)
		}
	}
}
