package httpapi

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/control"
	"github.com/pfsantosdasilva/live-service-screen/internal/library"
	"github.com/pfsantosdasilva/live-service-screen/internal/live"
	"github.com/pfsantosdasilva/live-service-screen/internal/media"
	"github.com/pfsantosdasilva/live-service-screen/internal/store"
	"github.com/pfsantosdasilva/live-service-screen/internal/worship"
)

type photoServer struct {
	controlServer
	dir string // of the files
}

// failingStore refuses to add an item.
type failingStore struct{ worship.Store }

func (failingStore) AddItem(context.Context, string, int64, worship.Change, time.Time) (worship.Service, error) {
	return worship.Service{}, errors.New("disk I/O error")
}

func newPhotoServer(t *testing.T, change func(*Deps, worship.Store, *media.Store)) photoServer {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "photos.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	dir := filepath.Join(t.TempDir(), "media")
	photos, err := media.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	kv := &switchKV{}
	hub := live.NewHub(kv, slog.New(slog.DiscardHandler))
	planner := worship.New(db).WithPhotos(photos)
	var deps Deps
	h, logs := sessionServer(t, func(d *Deps) {
		d.Songs, d.Services, d.Media = library.New(db), planner, photos
		d.Control = control.New(hub, planner.Orders())
		if change != nil {
			change(d, db, photos)
		}
		deps = *d
	})
	cookie := sessionCookie(t, do(h, call{method: "POST", body: loginBody}))
	return photoServer{controlServer{Handler: h, hub: hub, kv: kv, cookie: cookie, logs: logs.String, deps: deps}, dir}
}

// testJPEG is a small photo with an EXIF segment that names a place.
func testJPEG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 32, 24)), nil); err != nil {
		t.Fatal(err)
	}
	data := b.Bytes()
	body := []byte("Exif\x00\x00made up GPS position")
	segment := binary.BigEndian.AppendUint16([]byte{0xff, 0xe1}, uint16(len(body)+2)) //nolint:gosec // it is short
	return bytes.Join([][]byte{data[:2], segment, body, data[2:]}, nil)
}

type serviceState struct {
	ID      string
	Version int64
	Items   []struct {
		ID, Kind, Photo, Caption, Title string
		Slides                          int
	}
}

func decodeInto(t *testing.T, res *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(res.Body.Bytes(), v); err != nil {
		t.Fatalf("%v: %s", err, res.Body)
	}
}

// chosen creates a service and makes it current.
func (s photoServer) chosen(t *testing.T) serviceState {
	t.Helper()
	id := s.service(t)
	expect(t, s.send("PUT", "/v1/services/current", `{"id":"`+id+`"}`, nil), 204, "")
	return s.get(t, id)
}

func (s photoServer) get(t *testing.T, id string) serviceState {
	t.Helper()
	res := s.send("GET", "/v1/services/"+id, "", nil)
	expect(t, res, 200, `"items":`)
	var got serviceState
	decodeInto(t, res, &got)
	return got
}

func uploadHeader(s serviceState, caption string) map[string]string {
	return map[string]string{
		"Content-Type": "image/jpeg", serviceIDHeader: s.ID,
		serviceVersionHeader: strconv.FormatInt(s.Version, 10), captionHeader: caption,
	}
}

func (s photoServer) upload(t *testing.T, to serviceState, caption string) (string, serviceState) {
	t.Helper()
	res := s.send("POST", "/v1/control/photos", string(testJPEG(t)), uploadHeader(to, caption))
	expect(t, res, 201, `"item":`)
	var got struct {
		Item    string
		Service serviceState
	}
	decodeInto(t, res, &got)
	return got.Item, got.Service
}

func (s photoServer) files(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

// public asks as a viewer, who has no session.
func (s photoServer) public(method, photo string) *httptest.ResponseRecorder {
	res := httptest.NewRecorder()
	s.ServeHTTP(res, httptest.NewRequestWithContext(context.Background(), method, "/v1/live/media/"+photo, nil))
	return res
}

func TestPhotoOnTheScreens(t *testing.T) {
	s := newPhotoServer(t, nil)
	item, service := s.upload(t, s.chosen(t), "Telhado%20novo%20%E2%9C%93+1")
	if len(service.Items) != 1 || service.Version != 2 {
		t.Fatalf("service = %+v", service)
	}
	got := service.Items[0]
	if got.ID != item || got.Kind != "photo" || got.Caption != "Telhado novo ✓+1" || got.Title != got.Caption ||
		got.Slides != 1 || !media.ValidID(got.Photo) {
		t.Fatalf("item = %+v", got)
	}
	photo := got.Photo
	expect(t, s.send("GET", "/v1/control", "", nil), 200,
		`"slides":[{"text":"","label":"Telhado novo ✓+1","image":"`+photo+`"}],"photo":"`+photo+`","caption":"Telhado novo ✓+1"`)
	expect(t, s.send("POST", "/v1/control/next", s.body(`{"version":V}`), nil), 200, `"image":"`+photo+`"`)
	if state := s.hub.Current(); state.Image != photo || state.Text != "" || state.Label != "Telhado novo ✓+1" {
		t.Fatalf("state = %+v", state)
	}

	res := s.public("GET", photo)
	if res.Code != 200 || res.Header().Get("Content-Type") != "image/jpeg" ||
		res.Header().Get("Cache-Control") != "private, max-age=300" || res.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("GET = %d %v", res.Code, res.Header())
	}
	if bytes.Contains(res.Body.Bytes(), []byte{0xff, 0xe1}) || bytes.Contains(res.Body.Bytes(), []byte("GPS")) {
		t.Error("the metadata survived")
	}
	if _, err := jpeg.Decode(bytes.NewReader(res.Body.Bytes())); err != nil {
		t.Error(err)
	}
	if res := s.public("HEAD", photo); res.Code != 200 || res.Body.Len() != 0 {
		t.Errorf("HEAD = %d, %d bytes", res.Code, res.Body.Len())
	}
	if res := s.public("POST", photo); res.Code != 405 {
		t.Errorf("POST = %d", res.Code)
	}
	for _, bad := range []string{strings.Repeat("A", 26), "x", "..%2F..%2Fphotos.db", "%2e%2e%5cphotos.db"} {
		res := s.public("GET", bad)
		if res.Code != 404 {
			t.Errorf("GET %q = %d", bad, res.Code)
		}
		if res.Header().Get("Cache-Control") != "" {
			t.Errorf("a missing photo %q may be cached", bad)
		}
	}

	res = s.send("DELETE", "/v1/control/photos/"+item, "", nil)
	expect(t, res, 200, `"items":[]`)
	if state := s.hub.Current(); !state.Blank || state.Image != "" || state.Label != "" || state.Item != "" {
		t.Fatalf("state after the removal = %+v", state)
	}
	if res := s.public("GET", photo); res.Code != 404 {
		t.Errorf("GET after the removal = %d", res.Code)
	}
	if n := s.files(t); n != 0 {
		t.Errorf("%d files left", n)
	}
	expect(t, s.send("DELETE", "/v1/control/photos/"+item, "", nil), 404, `"not_found"`)
	if logs := s.logs(); strings.Contains(logs, "Telhado") {
		t.Error("the caption was logged")
	}
}

// A copied service shares the files, which stay until nothing refers to them.
func TestPhotoSharedByServices(t *testing.T) {
	s := newPhotoServer(t, nil)
	first := s.chosen(t)
	item, first := s.upload(t, first, "")
	item2, first := s.upload(t, first, "segunda")
	if first.Items[0].Title != "Foto" || first.Items[0].Caption != "" {
		t.Fatalf("without a caption = %+v", first.Items[0])
	}
	photo, photo2 := first.Items[0].Photo, first.Items[1].Photo

	res := s.send("POST", "/v1/services/"+first.ID+"/copy", `{"title":"Outro","date":"2026-01-11"}`, nil)
	expect(t, res, 201, photo)
	var copied serviceState
	decodeInto(t, res, &copied)

	// Removing from the current service keeps the file of the copy.
	expect(t, s.send("DELETE", "/v1/control/photos/"+item, "", nil), 200, item2)
	if s.public("GET", photo).Code != 200 {
		t.Fatal("a shared file is gone")
	}

	// An edit moves photos by id, and releases those it leaves out.
	first = s.get(t, first.ID)
	entries := `{"id":"` + copied.Items[1].ID + `"},{"id":"` + copied.Items[0].ID + `"}`
	put := func(version int64, entries string) *httptest.ResponseRecorder {
		return s.send("PUT", "/v1/services/"+copied.ID, `{"version":`+strconv.FormatInt(version, 10)+
			`,"title":"Outro","date":"2026-01-11","items":[`+entries+`]}`, nil)
	}
	res = put(copied.Version, entries)
	expect(t, res, 200, `"caption":"segunda"`)
	var moved serviceState
	decodeInto(t, res, &moved)
	if moved.Items[0].Photo != photo2 || moved.Items[1].Photo != photo {
		t.Fatalf("moved = %+v", moved)
	}
	expect(t, put(moved.Version, `{"id":"gone"}`), 400, `unknown id`)
	expect(t, put(moved.Version, `{"id":"`+copied.Items[0].ID+`"}`), 200, photo)
	if s.public("GET", photo).Code != 200 || s.public("GET", photo2).Code != 200 {
		t.Fatal("a file that a service still has is gone")
	}
	expect(t, s.send("DELETE", "/v1/services/"+first.ID, "", nil), 204, "")
	if s.public("GET", photo2).Code != 404 || s.public("GET", photo).Code != 200 {
		t.Fatal("the deleted service did not release its photo alone")
	}
	expect(t, s.send("DELETE", "/v1/services/"+copied.ID, "", nil), 204, "")
	if n := s.files(t); n != 0 {
		t.Errorf("%d files left", n)
	}
}

// An id alone does not stand for a song.
func TestPutIDAloneOfASong(t *testing.T) {
	s := newPhotoServer(t, nil)
	id := s.service(t)
	saved := s.put(t, id, 1, s.song(t, "Inventada", "um"))
	expect(t, s.send("PUT", "/v1/services/"+id, `{"version":2,"title":"Culto","date":"2026-01-04","items":[{"id":"`+
		saved.Items[0].ID+`"}]}`, nil), 400, `need one of song_id, reference or announcement`)
}

func TestUploadRefused(t *testing.T) {
	s := newPhotoServer(t, nil)
	good := string(testJPEG(t))
	// With no current service yet.
	expect(t, s.send("POST", "/v1/control/photos", good, uploadHeader(serviceState{ID: "x", Version: 1}, "")),
		409, `"no_current_service"`)
	service := s.chosen(t)
	var wide bytes.Buffer
	if err := jpeg.Encode(&wide, image.NewGray(image.Rect(0, 0, media.MaxSide+1, 1)), nil); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, body string
		header     map[string]string
		status     int
		code       string
	}{
		{"wrong type", good, map[string]string{"Content-Type": "image/gif"}, 415, "unsupported_media_type"},
		{"json", `{}`, map[string]string{"Content-Type": "application/json"}, 415, "unsupported_media_type"},
		{"text", "not a photo", nil, 400, "invalid_image"},
		{"truncated", good[:len(good)/2], nil, 400, "invalid_image"},
		{"too many pixels", wide.String(), nil, 413, "image_too_large"},
		{"too large", strings.Repeat("x", maxPhotoBody+1), nil, 413, "body_too_large"},
		{"no service", good, map[string]string{serviceIDHeader: ""}, 400, "invalid_headers"},
		{"no version", good, map[string]string{serviceVersionHeader: ""}, 400, "invalid_headers"},
		{"old version", good, map[string]string{serviceVersionHeader: "7"}, 409, "stale_version"},
		{"other service", good, map[string]string{serviceIDHeader: "other"}, 409, "stale_version"},
		{"long caption", good, map[string]string{captionHeader: strings.Repeat("x", 101)}, 400, "invalid_caption"},
		{"newline", good, map[string]string{captionHeader: "a%0Ab"}, 400, "invalid_caption"},
		{"not UTF-8", good, map[string]string{captionHeader: "%FF"}, 400, "invalid_caption"},
		{"bad escape", good, map[string]string{captionHeader: "100%"}, 400, "invalid_caption"},
		{"other site", good, map[string]string{"Sec-Fetch-Site": "cross-site"}, 403, "cross_origin"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			header := uploadHeader(service, "")
			for k, v := range tt.header {
				header[k] = v
			}
			expect(t, s.send("POST", "/v1/control/photos", tt.body, header), tt.status, `"code":"`+tt.code+`"`)
		})
	}
	loggedOut := s
	loggedOut.cookie = nil
	expect(t, loggedOut.send("POST", "/v1/control/photos", good, uploadHeader(service, "")), 401, `"unauthorized"`)
	expect(t, loggedOut.send("DELETE", "/v1/control/photos/x", "", nil), 401, `"unauthorized"`)
	expect(t, s.send("GET", "/v1/control/photos", "", nil), 405, `"method_not_allowed"`)
	expect(t, s.send("GET", "/v1/control/photos/x", "", nil), 405, `"method_not_allowed"`)
	if n := s.files(t); n != 0 || len(s.get(t, service.ID).Items) != 0 {
		t.Errorf("%d files or items left by refused uploads", n)
	}
}

func TestUploadWithoutRoom(t *testing.T) {
	s := newPhotoServer(t, nil)
	service := s.chosen(t)
	for range worship.MaxItems {
		_, service = s.upload(t, service, "")
	}
	expect(t, s.send("POST", "/v1/control/photos", string(testJPEG(t)), uploadHeader(service, "")),
		400, `"invalid_items"`)
	if n := s.files(t); n != worship.MaxItems {
		t.Errorf("files = %d", n)
	}
}

func TestUploadStoreFailureLeavesNoFile(t *testing.T) {
	s := newPhotoServer(t, func(d *Deps, db worship.Store, photos *media.Store) {
		d.Services = worship.New(failingStore{db}).WithPhotos(photos)
	})
	service := s.chosen(t)
	expect(t, s.send("POST", "/v1/control/photos", string(testJPEG(t)), uploadHeader(service, "")),
		500, `"internal_error"`)
	if n := s.files(t); n != 0 {
		t.Errorf("%d files left", n)
	}
}

func TestPhotosOnALaptop(t *testing.T) {
	s := newPhotoServer(t, func(d *Deps, _ worship.Store, _ *media.Store) { d.ReadOnlyLibrary = true })
	expect(t, s.send("POST", "/v1/control/photos", string(testJPEG(t)),
		uploadHeader(serviceState{ID: "x", Version: 1}, "")), 409, `"local_read_only"`)
	expect(t, s.send("DELETE", "/v1/control/photos/x", "", nil), 409, `"local_read_only"`)
}

// slowBody arrives in two halves with a pause between them.
type slowBody struct {
	parts [][]byte
	pause time.Duration
}

func (b *slowBody) Read(p []byte) (int, error) {
	if len(b.parts) == 0 {
		return 0, io.EOF
	}
	if len(b.parts) == 1 {
		time.Sleep(b.pause)
	}
	n := copy(p, b.parts[0])
	if b.parts[0] = b.parts[0][n:]; len(b.parts[0]) == 0 {
		b.parts = b.parts[1:]
	}
	return n, nil
}

// A slow phone is not cut off by the read timeout of the server.
func TestSlowUpload(t *testing.T) {
	s := newPhotoServer(t, nil)
	service := s.chosen(t)
	server := httptest.NewUnstartedServer(s.Handler)
	server.Config.ReadTimeout = 500 * time.Millisecond
	server.Start()
	defer server.Close()

	data := testJPEG(t)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+"/v1/control/photos",
		&slowBody{parts: [][]byte{data[:100], data[100:]}, pause: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range uploadHeader(service, "") {
		req.Header.Set(k, v)
	}
	req.AddCookie(s.cookie)
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d", res.StatusCode)
	}
}
