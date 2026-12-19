package contract

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3filter"

	"github.com/amornnan19/backroom/apps/api/internal/mailer"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
	"github.com/amornnan19/backroom/apps/api/internal/testdb"
)

const (
	uploadsBase   = "/api/v1/uploads"
	multipartType = "multipart/form-data; boundary=contractboundary"
	noUpload      = "01940900-0000-7000-8000-0000000000ff"
)

func init() {
	// The image responses are binary: hand them to the validator as they are.
	for _, mime := range []string{"image/jpeg", "image/png", "image/webp"} {
		openapi3filter.RegisterBodyDecoder(mime, openapi3filter.FileBodyDecoder)
	}
}

// notExercisedUploads lists documented uploads responses no test here can
// trigger, each with the reason. There are none.
var notExercisedUploads = map[string]string{}

// multipartBody is one `file` part holding content.
func multipartBody(content []byte) []byte {
	var b bytes.Buffer
	b.WriteString("--contractboundary\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.png\"\r\nContent-Type: image/png\r\n\r\n")
	b.Write(content)
	b.WriteString("\r\n--contractboundary--\r\n")
	return b.Bytes()
}

// pngMultipart is an upload request body holding a 2 by 2 PNG.
func pngMultipart(t *testing.T) []byte {
	t.Helper()
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return multipartBody(img.Bytes())
}

func TestUploadsResponsesMatchDocument(t *testing.T) {
	doc := loadDoc(t)
	pool := testdb.New(t)
	if err := seed.Run(context.Background(), pool); err != nil {
		t.Fatalf("seed: %v", err)
	}
	srv := newServer(t, pool, mailer.None{Logger: quietLog()})
	x := newExerciser(t, doc, srv.URL)

	login := x.do(call{method: "POST", path: authBase + "/login", body: map[string]any{"email": "owner@backroom.test", "password": seed.DevPassword}, want: 200})
	var session string
	for _, c := range login.cookies {
		if c.Name == "backroom_session" {
			session = c.Value
		}
	}
	me := x.do(call{method: "GET", path: authBase + "/me", session: session, want: 200})
	csrf, _ := me.data()["csrf_token"].(string)
	if session == "" || csrf == "" {
		t.Fatal("sign-in gave no session or csrf token")
	}
	hdr := map[string]string{"X-CSRF-Token": csrf}
	body := pngMultipart(t)

	// create
	x.do(call{method: "POST", path: uploadsBase, body: body, contentType: multipartType, want: 401})
	x.do(call{method: "POST", path: uploadsBase, body: body, contentType: multipartType, session: session, want: 403})
	x.do(call{method: "POST", path: uploadsBase, body: body, contentType: multipartType, session: session, header: map[string]string{"X-CSRF-Token": csrf, "Origin": evilOrigin}, want: 403})
	created := x.do(call{method: "POST", path: uploadsBase, body: body, contentType: multipartType, session: session, header: hdr, want: 201})
	id, _ := created.data()["id"].(string)
	if created.data()["mime"] != "image/png" || created.data()["url"] != uploadsBase+"/"+id+"/content" {
		t.Errorf("created %v", created.data())
	}
	// A text file is a valid request for the document and a refusal for the server.
	x.do(call{method: "POST", path: uploadsBase, body: multipartBody([]byte("not an image")), contentType: multipartType, session: session, header: hdr, want: 422})
	x.do(call{method: "POST", path: uploadsBase, body: "{}", contentType: "application/json", session: session, header: hdr, want: 422, invalid: true})
	x.do(call{method: "GET", path: uploadsBase, session: session, want: 405})

	// content
	item := uploadsBase + "/" + id + "/content"
	x.do(call{method: "GET", path: item, want: 401})
	got := x.do(call{method: "GET", path: item, session: session, want: 200})
	if got.header.Get("Content-Type") != "image/png" {
		t.Errorf("content type %q", got.header.Get("Content-Type"))
	}
	x.do(call{method: "GET", path: uploadsBase + "/" + noUpload + "/content", session: session, want: 404})
	x.do(call{method: "GET", path: uploadsBase + "/not-a-uuid/content", session: session, want: 404, invalid: true})
	x.do(call{method: "DELETE", path: item, session: session, header: hdr, want: 405})

	// 408: a body that is still arriving when the route's read deadline passes.
	slowUp := newServerWith(t, pool, mailer.None{Logger: quietLog()}, 200*time.Millisecond)
	slow := call{method: "POST", path: uploadsBase, body: body, contentType: multipartType, session: session, header: hdr, want: 408, trickle: 700 * time.Millisecond}
	x.at(slowUp.URL).do(slow)

	forbidWithoutPermissions(t, x, srv, pool, uploadsBase)

	// 503: both operations, while a table lock holds each statement past the
	// pool's statement timeout.
	short := slowPool(t, pool)
	busy := newServer(t, short, mailer.None{Logger: quietLog()})
	tx, err := pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	if _, err := tx.Exec(context.Background(), `lock table uploads in access exclusive mode`); err != nil {
		t.Fatal(err)
	}
	bx := x.at(busy.URL)
	for _, c := range []call{
		{method: "GET", path: item},
		{method: "POST", path: uploadsBase, body: body, contentType: multipartType},
	} {
		c.session, c.want = session, 503
		if c.method != "GET" {
			c.header = hdr
		}
		res := bx.do(c)
		if res.header.Get("Retry-After") == "" {
			t.Errorf("%s %s: 503 without Retry-After", c.method, c.path)
		}
	}

	x.requireExercised([]string{uploadsBase}, notExercisedUploads)
}
