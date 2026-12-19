package uploads_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/access"
	"github.com/amornnan19/backroom/apps/api/internal/auth"
	"github.com/amornnan19/backroom/apps/api/internal/config"
	"github.com/amornnan19/backroom/apps/api/internal/httpserver"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
	"github.com/amornnan19/backroom/apps/api/internal/mailer"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
	"github.com/amornnan19/backroom/apps/api/internal/tenant"
	"github.com/amornnan19/backroom/apps/api/internal/testdb"
	"github.com/amornnan19/backroom/apps/api/internal/uploads"
)

const base = "/api/v1/uploads"

// ownerID is the seeded owner, who the tests sign in as.
const ownerID = "01940300-0000-7000-8000-000000000001"

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type env struct {
	t       *testing.T
	pool    *pgxpool.Pool
	srv     *httptest.Server
	logs    *syncBuffer
	handler *uploads.Handler
	root    string // holds the upload directory and nothing else
	dir     string // the upload directory
	cookie  string
	csrf    string
}

// newEnv serves the real router over a seeded throwaway database and an empty
// upload directory, and signs the owner in. readPool is the pool the uploads
// handler uses; nil means the real one.
func newEnv(t *testing.T, readPool func(*pgxpool.Pool) *pgxpool.Pool) *env {
	t.Helper()
	return newEnvWith(t, readPool, 0, 0)
}

// newEnvWith is newEnv with the server's ReadTimeout set to serverRead and the
// uploads read deadline to uploadRead, each when above zero.
func newEnvWith(t *testing.T, readPool func(*pgxpool.Pool) *pgxpool.Pool, serverRead, uploadRead time.Duration) *env {
	t.Helper()
	t.Parallel()
	pool := testdb.New(t)
	if err := seed.Run(context.Background(), pool); err != nil {
		t.Fatalf("seed: %v", err)
	}
	e := &env{t: t, pool: pool, logs: &syncBuffer{}, root: t.TempDir()}
	e.dir = filepath.Join(e.root, "uploads")
	log := slog.New(slog.NewTextHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	authn := auth.New(pool, log, mailer.None{Logger: log}, auth.Options{PublicURL: "http://localhost:5173"})
	t.Cleanup(func() { _ = authn.Close(context.Background()) })
	up := pool
	if readPool != nil {
		up = readPool(pool)
	}
	h, err := uploads.New(up, log, e.dir)
	if err != nil {
		t.Fatal(err)
	}
	e.handler = h
	if uploadRead > 0 {
		h.SetReadTimeout(uploadRead)
	}
	srv, _ := httpserver.Build(config.Config{}, log, pool, func(r *httpx.Router) {
		authn.Register(r)
		h.Register(r.WithGuard(access.New(pool, log, authn, tenant.New(pool, log))))
	})
	e.srv = httptest.NewUnstartedServer(srv.Handler)
	if serverRead > 0 {
		e.srv.Config.ReadTimeout = serverRead
	}
	e.srv.Start()
	t.Cleanup(e.srv.Close)

	res := e.send(http.MethodPost, "/api/v1/auth/login", "application/json", []byte(`{"email":"owner@backroom.test","password":"`+seed.DevPassword+`"}`), nil)
	if res.status != 200 {
		t.Fatalf("login: %d %s", res.status, res.body)
	}
	for _, c := range res.cookies {
		if c.Name == auth.CookieName {
			e.cookie = c.Value
		}
	}
	res = e.send(http.MethodGet, "/api/v1/auth/me", "", nil, map[string]string{"Cookie": auth.CookieName + "=" + e.cookie})
	data, _ := res.json()["data"].(map[string]any)
	e.csrf, _ = data["csrf_token"].(string)
	if e.cookie == "" || e.csrf == "" {
		t.Fatal("sign-in gave no session or csrf token")
	}
	return e
}

type resp struct {
	status  int
	header  http.Header
	body    []byte
	cookies []*http.Cookie
}

func (r resp) json() map[string]any {
	var m map[string]any
	if err := json.Unmarshal(r.body, &m); err != nil {
		return nil
	}
	return m
}

func (r resp) data() map[string]any {
	d, _ := r.json()["data"].(map[string]any)
	return d
}

func (r resp) fieldErrors(field string) []any {
	errs, _ := r.json()["errors"].(map[string]any)
	list, _ := errs[field].([]any)
	return list
}

// noRedirect keeps a redirect visible as a response.
var client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (e *env) send(method, path, contentType string, body []byte, headers map[string]string) resp {
	e.t.Helper()
	return e.sendReader(method, path, contentType, bytes.NewReader(body), headers)
}

func (e *env) sendReader(method, path, contentType string, body io.Reader, headers map[string]string) resp {
	e.t.Helper()
	req, err := http.NewRequest(method, e.srv.URL+path, body)
	if err != nil {
		e.t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := client.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	out, err := io.ReadAll(res.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp{status: res.StatusCode, header: res.Header, body: out, cookies: res.Cookies()}
}

func (e *env) authed() map[string]string {
	return map[string]string{"Cookie": auth.CookieName + "=" + e.cookie, "X-CSRF-Token": e.csrf}
}

const boundary = "backroomtestboundary"

// multipart builds a body with one part: the field name, the raw file name
// (written as given, so a hostile one reaches the server), the part's own
// Content-Type and the content.
func multipart(field, filename, contentType string, content []byte) ([]byte, string) {
	var b bytes.Buffer
	b.WriteString("--" + boundary + "\r\nContent-Disposition: form-data; name=\"" + field + "\"")
	if filename != "" {
		b.WriteString("; filename=\"" + filename + "\"")
	}
	b.WriteString("\r\n")
	if contentType != "" {
		b.WriteString("Content-Type: " + contentType + "\r\n")
	}
	b.WriteString("\r\n")
	b.Write(content)
	b.WriteString("\r\n--" + boundary + "--\r\n")
	return b.Bytes(), "multipart/form-data; boundary=" + boundary
}

// upload sends one file as the signed-in owner.
func (e *env) upload(filename, contentType string, content []byte) resp {
	e.t.Helper()
	body, ct := multipart("file", filename, contentType, content)
	return e.send(http.MethodPost, base, ct, body, e.authed())
}

func (e *env) get(path string) resp {
	e.t.Helper()
	return e.send(http.MethodGet, path, "", nil, e.authed())
}

// The test images are built here, a few hundred bytes each.

func pngBytes(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func jpegBytes(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// webpBytes is a 1 by 1 lossless WebP, 38 bytes.
func webpBytes(t *testing.T) []byte {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// padded is a PNG header followed by zeros, n bytes in all: enough for the
// type check, and exactly the size a test asks for.
func padded(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	copy(b, pngBytes(t))
	return b
}

func (e *env) files() []string {
	e.t.Helper()
	entries, err := os.ReadDir(e.dir)
	if err != nil {
		e.t.Fatal(err)
	}
	var names []string
	for _, f := range entries {
		names = append(names, f.Name())
	}
	return names
}

func (e *env) rows() int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), `select count(*) from uploads`).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

type row struct {
	Path, Mime string
	Size       int64
	StaffID    string
}

func (e *env) row(id string) row {
	e.t.Helper()
	var r row
	err := e.pool.QueryRow(context.Background(), `select path, mime, size, staff_id::text from uploads where id = $1`, id).Scan(&r.Path, &r.Mime, &r.Size, &r.StaffID)
	if err != nil {
		e.t.Fatalf("upload %s: %v", id, err)
	}
	return r
}

func TestUploadStoresEachImageTypeAndServesItBack(t *testing.T) {
	e := newEnv(t, nil)
	for _, tc := range []struct {
		name, mime, ext string
		content         []byte
	}{
		{"photo.jpg", "image/jpeg", "jpg", jpegBytes(t)},
		{"photo.png", "image/png", "png", pngBytes(t)},
		{"photo.webp", "image/webp", "webp", webpBytes(t)},
	} {
		t.Run(tc.mime, func(t *testing.T) {
			res := e.upload(tc.name, tc.mime, tc.content)
			if res.status != 201 {
				t.Fatalf("upload: %d %s", res.status, res.body)
			}
			d := res.data()
			id, _ := d["id"].(string)
			if _, err := uuid.Parse(id); err != nil {
				t.Fatalf("id %q is not a uuid", id)
			}
			if d["mime"] != tc.mime || d["size"] != float64(len(tc.content)) || d["url"] != base+"/"+id+"/content" || d["created_at"] == nil {
				t.Errorf("response %v", d)
			}
			if len(d) != 5 {
				t.Errorf("response has %d fields, want id, mime, size, url, created_at: %v", len(d), d)
			}
			stored, err := os.ReadFile(filepath.Join(e.dir, id+"."+tc.ext))
			if err != nil || !bytes.Equal(stored, tc.content) {
				t.Errorf("the stored file %s.%s: %v", id, tc.ext, err)
			}
			r := e.row(id)
			if r.Path != id+"."+tc.ext || r.Mime != tc.mime || r.Size != int64(len(tc.content)) || r.StaffID != ownerID {
				t.Errorf("row %+v", r)
			}

			got := e.get(d["url"].(string))
			if got.status != 200 || !bytes.Equal(got.body, tc.content) {
				t.Fatalf("content: %d, %d bytes, want %d", got.status, len(got.body), len(tc.content))
			}
			for k, want := range map[string]string{
				"Content-Type":                 tc.mime,
				"X-Content-Type-Options":       "nosniff",
				"Content-Security-Policy":      "default-src 'none'; sandbox",
				"Content-Disposition":          "inline",
				"Cross-Origin-Resource-Policy": "same-origin",
				"Cache-Control":                "private, max-age=31536000, immutable",
			} {
				if g := got.header.Get(k); g != want {
					t.Errorf("%s = %q, want %q", k, g, want)
				}
			}
		})
	}
	if names := e.files(); len(names) != 3 {
		t.Errorf("the directory holds %v, want the three images", names)
	}
}

func TestContentSupportsRangeRequests(t *testing.T) {
	e := newEnv(t, nil)
	content := padded(t, 1000)
	id := e.upload("a.png", "image/png", content).data()["id"].(string)
	res := e.send(http.MethodGet, base+"/"+id+"/content", "", nil, map[string]string{
		"Cookie": auth.CookieName + "=" + e.cookie, "Range": "bytes=10-19",
	})
	if res.status != 206 || !bytes.Equal(res.body, content[10:20]) {
		t.Errorf("range: %d, %d bytes", res.status, len(res.body))
	}
}

func TestTheTypeComesFromTheContentNotFromTheClient(t *testing.T) {
	e := newEnv(t, nil)
	// A PNG labelled as text with a text name is a PNG.
	res := e.upload("x.txt", "text/plain", pngBytes(t))
	if res.status != 201 || res.data()["mime"] != "image/png" {
		t.Errorf("a PNG sent as text: %d %s", res.status, res.body)
	}
	id := res.data()["id"].(string)
	if r := e.row(id); r.Mime != "image/png" || r.Path != id+".png" {
		t.Errorf("row %+v", r)
	}

	refused := map[string][]byte{
		"text":     []byte("hello, this is not an image"),
		"svg":      []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"html":     []byte(`<!DOCTYPE html><html><script>alert(1)</script></html>`),
		"gif":      []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"),
		"pdf":      []byte("%PDF-1.4\n"),
		"a header": []byte("\x89PN"), // the start of a PNG signature, not a PNG
	}
	files := len(e.files())
	rows := e.rows()
	for name, content := range refused {
		// Named and labelled as a PNG, and still refused.
		res := e.upload("photo.png", "image/png", content)
		if res.status != 422 || len(res.fieldErrors("file")) != 1 || res.fieldErrors("file")[0] != "must be a JPEG, PNG or WebP image" {
			t.Errorf("%s: %d %s", name, res.status, res.body)
		}
	}
	if len(e.files()) != files || e.rows() != rows {
		t.Errorf("a refused file left %v and %d rows", e.files(), e.rows()-rows)
	}
}

func TestTheSizeLimit(t *testing.T) {
	e := newEnv(t, nil)
	const limit = 5 << 20
	if res := e.upload("a.png", "image/png", padded(t, limit)); res.status != 201 || res.data()["size"] != float64(limit) {
		t.Fatalf("exactly 5 MiB: %d %.200s", res.status, res.body)
	}
	if e.rows() != 1 || len(e.files()) != 1 {
		t.Fatalf("after the accepted file: %d rows, %v", e.rows(), e.files())
	}
	res := e.upload("a.png", "image/png", padded(t, limit+1))
	if res.status != 422 || len(res.fieldErrors("file")) != 1 || res.fieldErrors("file")[0] != "is too large" {
		t.Errorf("5 MiB + 1: %d %.200s", res.status, res.body)
	}
	if e.rows() != 1 || len(e.files()) != 1 {
		t.Errorf("after the refused file: %d rows, %v", e.rows(), e.files())
	}
}

// countingReader counts what the client sent.
type countingReader struct {
	r  io.Reader
	n  int64
	mu sync.Mutex
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.mu.Lock()
	c.n += int64(n)
	c.mu.Unlock()
	return n, err
}

func (c *countingReader) count() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

func TestAHugeBodyIsRefusedWithoutReadingItAll(t *testing.T) {
	const size = 64 << 20
	// A file part over the limit, and a part of another name over the cap of
	// the whole body (the handler never meets a `file` part in it).
	file, fileType := multipart("file", "big.png", "image/png", padded(t, size))
	other, otherType := multipart("notes", "", "", make([]byte, size))
	for name, tc := range map[string]struct {
		body        []byte
		contentType string
	}{
		"a file":                      {file, fileType},
		"a part that is not the file": {other, otherType},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, nil)
			cr := &countingReader{r: bytes.NewReader(tc.body)}
			req, err := http.NewRequest(http.MethodPost, e.srv.URL+base, cr)
			if err != nil {
				t.Fatal(err)
			}
			req.ContentLength = int64(len(tc.body))
			req.Header.Set("Content-Type", tc.contentType)
			for k, v := range e.authed() {
				req.Header.Set(k, v)
			}
			res, err := client.Do(req)
			if err != nil {
				// The server may close the connection before the client has
				// finished writing, which the client reports instead of the
				// answer.
				t.Logf("the client saw: %v", err)
			} else {
				defer res.Body.Close()
				out, _ := io.ReadAll(res.Body)
				if res.StatusCode != 422 || !strings.Contains(string(out), "is too large") {
					t.Errorf("64 MiB: %d %.200s", res.StatusCode, out)
				}
			}
			if got := cr.count(); got >= int64(len(tc.body)) {
				t.Errorf("the client sent all %d bytes: the server read the whole body", got)
			}
			if e.rows() != 0 || len(e.files()) != 0 {
				t.Errorf("a refused body left %d rows and %v", e.rows(), e.files())
			}
		})
	}
}

func TestAMissingOrEmptyFileIs422(t *testing.T) {
	e := newEnv(t, nil)
	other, otherType := multipart("photo", "a.png", "image/png", pngBytes(t))
	empty, emptyType := multipart("file", "a.png", "image/png", nil)
	for name, tc := range map[string]struct {
		contentType string
		body        []byte
	}{
		"another field name": {otherType, other},
		"an empty file":      {emptyType, empty},
		"a JSON body":        {"application/json", []byte(`{"file":"x"}`)},
		"plain text":         {"text/plain", []byte("x")},
		"no content type":    {"", []byte("x")},
		"no body":            {"multipart/form-data; boundary=" + boundary, nil},
		"no closing boundary": {"multipart/form-data; boundary=" + boundary,
			[]byte("--" + boundary + "\r\nContent-Disposition: form-data; name=\"x\"\r\n\r\nabc")},
	} {
		res := e.send(http.MethodPost, base, tc.contentType, tc.body, e.authed())
		if res.status != 422 || len(res.fieldErrors("file")) != 1 || res.fieldErrors("file")[0] != "is required" {
			t.Errorf("%s: %d %s", name, res.status, res.body)
		}
	}
	if e.rows() != 0 || len(e.files()) != 0 {
		t.Errorf("left %d rows and %v", e.rows(), e.files())
	}
}

func TestOnlyTheFirstFilePartIsUsed(t *testing.T) {
	e := newEnv(t, nil)
	first, second := pngBytes(t), jpegBytes(t)
	var b bytes.Buffer
	for _, p := range [][]byte{first, second} {
		b.WriteString("--" + boundary + "\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a\"\r\n\r\n")
		b.Write(p)
		b.WriteString("\r\n")
	}
	b.WriteString("--" + boundary + "--\r\n")
	res := e.send(http.MethodPost, base, "multipart/form-data; boundary="+boundary, b.Bytes(), e.authed())
	if res.status != 201 || res.data()["mime"] != "image/png" || e.rows() != 1 {
		t.Errorf("%d %s, %d rows", res.status, res.body, e.rows())
	}
}

func TestUploadNeedsASessionAndTheCSRFToken(t *testing.T) {
	e := newEnv(t, nil)
	body, ct := multipart("file", "a.png", "image/png", pngBytes(t))
	if res := e.send(http.MethodPost, base, ct, body, nil); res.status != 401 {
		t.Errorf("no session: %d", res.status)
	}
	if res := e.send(http.MethodPost, base, ct, body, map[string]string{"Cookie": auth.CookieName + "=" + e.cookie}); res.status != 403 {
		t.Errorf("no csrf token: %d", res.status)
	}
	if res := e.send(http.MethodGet, base+"/"+uuid.NewString()+"/content", "", nil, nil); res.status != 401 {
		t.Errorf("content without a session: %d", res.status)
	}
	if e.rows() != 0 || len(e.files()) != 0 {
		t.Errorf("left %d rows and %v", e.rows(), e.files())
	}
}

func TestTheClientsFileNameIsNeverUsed(t *testing.T) {
	e := newEnv(t, nil)
	outside := filepath.Join(t.TempDir(), "evil.png")
	// A NUL byte cannot be written into a header: Go's parser refuses the whole
	// part (422, below), so it is sent in the RFC 2231 form, which it accepts.
	names := []string{"../../etc/passwd", `..\x.png`, outside, "../uploads/../x.png", "secret-name-marker.png", "*photo%00.png"}
	var ids []string
	for _, name := range names {
		var res resp
		if rest, ok := strings.CutPrefix(name, "*"); ok {
			body, ct := multipart("file", "", "image/png", pngBytes(t))
			body = bytes.Replace(body, []byte(`name="file"`), []byte(`name="file"; filename*=UTF-8''`+rest), 1)
			res = e.send(http.MethodPost, base, ct, body, e.authed())
		} else {
			res = e.upload(name, "image/png", pngBytes(t))
		}
		if res.status != 201 {
			t.Fatalf("%q: %d %s", name, res.status, res.body)
		}
		id := res.data()["id"].(string)
		ids = append(ids, id)
		if r := e.row(id); r.Path != id+".png" {
			t.Errorf("%q: stored as %q", name, r.Path)
		}
	}
	want := make([]string, len(ids))
	for i, id := range ids {
		want[i] = id + ".png"
	}
	slices.Sort(want)
	if got := e.files(); !slices.Equal(got, want) {
		t.Errorf("the directory holds %v, want %v", got, want)
	}
	// A raw NUL never reaches the handler, and nothing is stored for it.
	if res := e.upload("photo\x00.png", "image/png", pngBytes(t)); res.status != 422 || len(e.files()) != len(ids) || e.rows() != len(ids) {
		t.Errorf("a raw NUL in the file name: %d %s", res.status, res.body)
	}
	// Nothing was created next to the directory or at the absolute path.
	entries, _ := os.ReadDir(e.root)
	if len(entries) != 1 || entries[0].Name() != "uploads" {
		t.Errorf("the parent directory holds %v", entries)
	}
	if _, err := os.Stat(outside); err == nil {
		t.Error("a file was written at the client's absolute path")
	}
	if logs := e.logs.String(); strings.Contains(logs, "passwd") || strings.Contains(logs, "secret-name-marker") {
		t.Error("the client's file name was logged")
	}
}

func TestContentRefusesWhatIsNotAnUploadId(t *testing.T) {
	// The handler's pool is closed: any statement it runs fails with a 500, so
	// a 404 proves the id was refused before SQL.
	e := newEnv(t, func(p *pgxpool.Pool) *pgxpool.Pool {
		closed, err := pgxpool.New(context.Background(), p.Config().ConnString())
		if err != nil {
			t.Fatal(err)
		}
		closed.Close()
		return closed
	})
	if err := os.WriteFile(filepath.Join(e.root, "secret"), []byte("top-secret-content"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{
		"not-a-uuid", "%2e%2e%2fsecret", "%2e%2e", "uploads", "01940200000070008000000000000001", // 32 characters
		"{01940300-0000-7000-8000-000000000001}", "urn:uuid:01940200-0000-7000-8000-000000000001",
	} {
		res := e.get(base + "/" + id + "/content")
		if res.status != 404 || strings.Contains(string(res.body), "top-secret") {
			t.Errorf("%s: %d %s", id, res.status, res.body)
		}
	}
	// A well-formed id does reach SQL, which is closed here.
	if res := e.get(base + "/" + uuid.NewString() + "/content"); res.status != 500 {
		t.Errorf("a well-formed id reached no SQL: %d", res.status)
	}
	// A path that climbs out is cleaned by the server's mux and never reaches
	// the handler with a file name.
	for _, p := range []string{base + "/../secret", base + "/x/../../secret", base + "/..%2fsecret", base + "/../content"} {
		if res := e.get(p); res.status == 200 || strings.Contains(string(res.body), "top-secret") {
			t.Errorf("%s: %d", p, res.status)
		}
	}
}

func TestContentOfAnUnknownIdIs404(t *testing.T) {
	e := newEnv(t, nil)
	res := e.get(base + "/" + uuid.NewString() + "/content")
	if res.status != 404 || res.json()["message"] != "not found" {
		t.Errorf("%d %s", res.status, res.body)
	}
}

func TestContentOfARowWhoseFileIsGoneIs404AndLogged(t *testing.T) {
	e := newEnv(t, nil)
	id := e.upload("a.png", "image/png", pngBytes(t)).data()["id"].(string)
	if err := os.Remove(filepath.Join(e.dir, id+".png")); err != nil {
		t.Fatal(err)
	}
	res := e.get(base + "/" + id + "/content")
	if res.status != 404 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	logs := e.logs.String()
	if !strings.Contains(logs, "level=ERROR") || !strings.Contains(logs, "the file of an upload is missing") || !strings.Contains(logs, id) {
		t.Errorf("a missing file is not logged at error level: %s", logs)
	}
	if strings.Contains(logs, e.dir) || strings.Contains(logs, id+".png") {
		t.Errorf("the log names the path: %s", logs)
	}
}

func TestContentNeverLeavesTheUploadDirectory(t *testing.T) {
	e := newEnv(t, nil)
	secret := []byte("top-secret-content")
	if err := os.WriteFile(filepath.Join(e.root, "secret.png"), secret, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(e.dir, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.dir, "sub", "x.png"), secret, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"../secret.png", "sub/x.png", "..", ".", "/etc/hosts", `..\secret.png`} {
		id := uuid.Must(uuid.NewV7())
		_, err := e.pool.Exec(context.Background(),
			`insert into uploads (id, path, mime, size, staff_id) values ($1, $2, 'image/png', 1, $3)`, id, p, ownerID)
		if err != nil {
			t.Fatal(err)
		}
		res := e.get(base + "/" + id.String() + "/content")
		if p == `..\secret.png` {
			// A backslash is an ordinary character in a file name on this
			// platform: the name is a bare file that does not exist.
			if res.status != 404 {
				t.Errorf("%q: %d", p, res.status)
			}
			continue
		}
		if res.status != 500 || res.json()["message"] != "internal server error" || strings.Contains(string(res.body), "top-secret") {
			t.Errorf("%q: %d %.100s", p, res.status, res.body)
		}
	}
}

func TestAFailedInsertRemovesTheFile(t *testing.T) {
	e := newEnv(t, nil)
	// A staff id that does not exist: the foreign key refuses the row.
	e.handler.SetStaffID(func(context.Context) (uuid.UUID, bool) { return uuid.New(), true })
	res := e.upload("a.png", "image/png", pngBytes(t))
	if res.status != 422 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	if e.rows() != 0 || len(e.files()) != 0 {
		t.Errorf("a failed insert left %d rows and %v", e.rows(), e.files())
	}
}

func TestNewCreatesTheDirectoryAndRefusesOneThatCannotBeUsed(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := filepath.Join(t.TempDir(), "a", "b")
	if _, err := uploads.New(nil, log, dir); err != nil {
		t.Fatalf("a new directory: %v", err)
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o750 {
		t.Errorf("directory: %v, %v", info, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("the start-up probe left %v", entries)
	}
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := uploads.New(nil, log, filepath.Join(file, "x")); err == nil {
		t.Error("a directory below a file was accepted")
	}
	if os.Geteuid() != 0 {
		ro := filepath.Join(t.TempDir(), "ro")
		if err := os.Mkdir(ro, 0o500); err != nil {
			t.Fatal(err)
		}
		if _, err := uploads.New(nil, log, ro); err == nil {
			t.Error("a directory that cannot be written to was accepted")
		}
	}
}

func TestWrongMethodIs405(t *testing.T) {
	e := newEnv(t, nil)
	id := e.upload("a.png", "image/png", pngBytes(t)).data()["id"].(string)
	for _, tc := range []struct{ method, path, allow string }{
		{http.MethodGet, base, "POST"},
		{http.MethodDelete, base + "/" + id + "/content", "GET"},
		{http.MethodPut, base + "/" + id + "/content", "GET"},
	} {
		res := e.send(tc.method, tc.path, "", nil, e.authed())
		if res.status != 405 || res.header.Get("Allow") != tc.allow {
			t.Errorf("%s %s: %d Allow %q", tc.method, tc.path, res.status, res.header.Get("Allow"))
		}
	}
}

// trickle sends a PNG of 4 KiB as one upload, the first half at once and the
// rest after pause, and returns the response.
func (e *env) trickle(pause time.Duration) resp {
	e.t.Helper()
	body, ct := multipart("file", "a.png", "image/png", padded(e.t, 4096))
	pr, pw := io.Pipe()
	go func() {
		_, _ = pw.Write(body[:len(body)/2])
		time.Sleep(pause)
		_, err := pw.Write(body[len(body)/2:])
		_ = pw.CloseWithError(err)
	}()
	return e.sendReader(http.MethodPost, base, ct, pr, e.authed())
}

func TestASlowUploadOutlivesTheServersReadTimeout(t *testing.T) {
	// The server gives up on a request body after 200 ms; the route's own
	// deadline replaces that, so an upload that takes 600 ms still succeeds.
	e := newEnvWith(t, nil, 200*time.Millisecond, 0)
	res := e.trickle(600 * time.Millisecond)
	if res.status != 201 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	if e.rows() != 1 || len(e.files()) != 1 {
		t.Errorf("%d rows, files %v", e.rows(), e.files())
	}
}

func TestAnUploadPastItsDeadlineIs408AndLeavesNothing(t *testing.T) {
	e := newEnvWith(t, nil, 200*time.Millisecond, 200*time.Millisecond)
	res := e.trickle(600 * time.Millisecond)
	if res.status != 408 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	if got := res.json()["message"]; got != "request timeout" || res.json()["statusCode"] != float64(408) {
		t.Errorf("body %s", res.body)
	}
	if e.rows() != 0 || len(e.files()) != 0 {
		t.Errorf("a timed out upload left %d rows and %v", e.rows(), e.files())
	}
}

func TestContentCarriesTheCrossOriginResourcePolicy(t *testing.T) {
	e := newEnv(t, nil)
	id := e.upload("a.png", "image/png", pngBytes(t)).data()["id"].(string)
	if got := e.get(base + "/" + id + "/content").header.Get("Cross-Origin-Resource-Policy"); got != "same-origin" {
		t.Errorf("Cross-Origin-Resource-Policy = %q", got)
	}
}

func TestNewRemovesOnlyOldTemporaryFiles(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	old := time.Now().Add(-2 * time.Hour)
	write := func(name string, mtime time.Time) {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	write(".upload-old", old)
	write(".upload-fresh", time.Now().Add(-5*time.Minute))
	write("01940900-0000-7000-8000-000000000001.png", old) // stored, old, not a temp file
	if _, err := uploads.New(nil, log, dir); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	var names []string
	for _, f := range entries {
		names = append(names, f.Name())
	}
	slices.Sort(names)
	if want := []string{".upload-fresh", "01940900-0000-7000-8000-000000000001.png"}; !slices.Equal(names, want) {
		t.Errorf("the directory holds %v, want %v", names, want)
	}
}
