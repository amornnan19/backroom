package contract

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"
)

// exerciser sends real HTTP requests to a server and checks every one of them,
// request and response, against the document. It records which (operation,
// status) pairs were answered, so a documented response nobody ever triggers
// fails the test.
type exerciser struct {
	t      *testing.T
	base   string
	doc    *openapi3.T
	router routers.Router
	client *http.Client
	seen   map[string]bool // "METHOD /path status"
}

func newExerciser(t *testing.T, doc *openapi3.T, base string) *exerciser {
	t.Helper()
	// The router matches an absolute URL against servers, and the document's
	// server is the relative "/" (checked in TestDocumentIsValid), so route by
	// path alone.
	local := *doc
	local.Servers = nil
	router, err := legacy.NewRouter(&local)
	if err != nil {
		t.Fatalf("build the document router: %v", err)
	}
	return &exerciser{
		t: t, base: base, doc: doc, router: router, seen: map[string]bool{},
		client: &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

// at returns an exerciser for another server that shares the document and the
// record of what was exercised.
func (x *exerciser) at(base string) *exerciser {
	c := *x
	c.base = base
	return &c
}

// call describes one request and the status it must get.
type call struct {
	method, path string
	body         any // nil: none; string or []byte: sent as is; otherwise JSON
	contentType  string
	header       map[string]string
	session      string // session cookie value
	want         int
	// invalid marks a request that breaks the documented request on purpose.
	invalid bool
	// alt are statuses also accepted besides want (a throttle that may or may
	// not have tripped yet).
	alt []int
	// trickle, when set, sends the body half at once and the rest after this
	// long, so a server with a short read deadline gives up on it.
	trickle time.Duration
}

// orStatus accepts any of the statuses; the first is reported as wanted.
func (c call) orStatus(statuses ...int) call {
	c.want, c.alt = statuses[0], statuses[1:]
	return c
}

type result struct {
	status  int
	header  http.Header
	body    []byte
	cookies []*http.Cookie
}

func (r result) json() map[string]any {
	var m map[string]any
	if err := json.Unmarshal(r.body, &m); err != nil {
		return nil
	}
	return m
}

func (r result) data() map[string]any {
	d, _ := r.json()["data"].(map[string]any)
	return d
}

func (x *exerciser) newRequest(c call) *http.Request {
	x.t.Helper()
	var payload []byte
	switch b := c.body.(type) {
	case nil:
	case string:
		payload = []byte(b)
	case []byte:
		payload = b
	default:
		var err error
		if payload, err = json.Marshal(b); err != nil {
			x.t.Fatal(err)
		}
	}
	req, err := http.NewRequest(c.method, x.base+c.path, bytes.NewReader(payload))
	if err != nil {
		x.t.Fatal(err)
	}
	if c.body != nil {
		ct := c.contentType
		if ct == "" {
			ct = "application/json"
		}
		req.Header.Set("Content-Type", ct)
	}
	for k, v := range c.header {
		req.Header.Set(k, v)
	}
	if c.session != "" {
		req.AddCookie(&http.Cookie{Name: "backroom_session", Value: c.session}) // the name when the server runs without Secure
	}
	return req
}

var noAuth = &openapi3filter.Options{AuthenticationFunc: openapi3filter.NoopAuthenticationFunc}

// do sends the request and fails the test unless the request is valid per the
// document (unless marked invalid), the status is the wanted one, and the
// response (status, headers, body) is valid per the document.
func (x *exerciser) do(c call) result {
	x.t.Helper()
	label := c.method + " " + c.path
	req := x.newRequest(c)
	if c.trickle > 0 {
		whole, _ := io.ReadAll(req.Body)
		pr, pw := io.Pipe()
		go func() {
			_, _ = pw.Write(whole[:len(whole)/2])
			time.Sleep(c.trickle)
			_, err := pw.Write(whole[len(whole)/2:])
			_ = pw.CloseWithError(err)
		}()
		req.Body = pr
	}
	res, err := x.client.Do(req)
	if err != nil {
		x.t.Fatalf("%s: %v", label, err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		x.t.Fatalf("%s: read body: %v", label, err)
	}
	out := result{status: res.StatusCode, header: res.Header, body: body, cookies: res.Cookies()}
	if out.status != c.want && !slices.Contains(c.alt, out.status) {
		x.t.Errorf("%s: status %d, want %d (body: %.120s)", label, out.status, c.want, body)
		return out
	}

	if c.method == http.MethodHead {
		// Not an operation of the document (see TestRoutesAgreeWithDocument):
		// the caller compares it with the GET.
		return out
	}

	// The route in the document: the operation itself, a sibling operation of
	// the path for a method it does not have (405), or a 404 stand-in.
	vreq := x.newRequest(c)
	route, pathParams, err := x.router.FindRoute(vreq)
	var covered []string // the operations this exchange exercised
	switch {
	case err == nil:
		covered = []string{c.method + " " + route.Path}
		if !c.invalid {
			in := &openapi3filter.RequestValidationInput{Request: vreq, PathParams: pathParams, Route: route, Options: noAuth}
			if err := openapi3filter.ValidateRequest(context.Background(), in); err != nil {
				x.t.Errorf("%s: the request does not match the document: %v", label, err)
			}
		}
	case isRouteError(err, routers.ErrMethodNotAllowed),
		// The router reports a method a templated path lacks as an unknown
		// path; the document's own lookup below tells the two apart.
		c.want == http.StatusMethodNotAllowed && isRouteError(err, routers.ErrPathNotFound):
		docPath, item := x.pathItem(c.path)
		if item == nil || len(item.Operations()) == 0 {
			x.t.Fatalf("%s: 405 on a path the document does not list", label)
		}
		var methods []string
		for m, op := range item.Operations() {
			methods = append(methods, m)
			route = &routers.Route{Spec: x.doc, Path: docPath, PathItem: item, Method: m, Operation: op}
			covered = append(covered, m+" "+docPath)
		}
		if c.path == "/healthz" || c.path == "/readyz" {
			methods = append(methods, http.MethodHead) // the one undocumented method
		}
		slices.Sort(methods)
		if got, want := out.header.Get("Allow"), strings.Join(methods, ", "); got != want {
			x.t.Errorf("%s: Allow = %q, the document lists %q", label, got, want)
		}
	default:
		if c.want != http.StatusNotFound {
			x.t.Fatalf("%s: not in the document: %v", label, err)
		}
		route = &routers.Route{Spec: x.doc, Path: c.path, PathItem: &openapi3.PathItem{}, Method: c.method,
			Operation: &openapi3.Operation{Responses: openapi3.NewResponses(openapi3.WithStatus(404, &openapi3.ResponseRef{
				Ref: "#/components/responses/NotFound", Value: x.doc.Components.Responses["NotFound"].Value,
			}))}}
	}

	rin := &openapi3filter.ResponseValidationInput{
		RequestValidationInput: &openapi3filter.RequestValidationInput{Request: vreq, PathParams: pathParams, Route: route, Options: noAuth},
		Status:                 out.status,
		Header:                 out.header,
		Options:                &openapi3filter.Options{IncludeResponseStatus: true, AuthenticationFunc: openapi3filter.NoopAuthenticationFunc},
	}
	rin.SetBodyBytes(body)
	if err := openapi3filter.ValidateResponse(context.Background(), rin); err != nil {
		x.t.Errorf("%s: the %d response does not match the document: %v", label, out.status, err)
	}
	// The origin check and the 404 for an unknown path run outside the auth
	// routes, so those two answers are not marked no-store.
	if strings.HasPrefix(c.path, "/api/v1/auth/") && out.status != http.StatusNotFound && req.Header.Get("Origin") == "" {
		if got := out.header.Get("Cache-Control"); got != "no-store" {
			x.t.Errorf("%s: Cache-Control = %q, want no-store on every auth response", label, got)
		}
	}
	if out.header.Get("X-Request-Id") == "" {
		x.t.Errorf("%s: no X-Request-Id", label)
	}
	for _, k := range covered {
		x.seen[k+" "+itoa(out.status)] = true
	}
	return out
}

// pathItem finds the document's entry for a served path: the exact key, or a
// templated one (`/suppliers/{id}`) whose placeholders match one segment each.
func (x *exerciser) pathItem(path string) (string, *openapi3.PathItem) {
	if item := x.doc.Paths.Value(path); item != nil {
		return path, item
	}
	for key, item := range x.doc.Paths.Map() {
		if !strings.Contains(key, "{") {
			continue
		}
		pattern := "^" + placeholder.ReplaceAllString(regexp.QuoteMeta(key), "[^/]+") + "$"
		if ok, _ := regexp.MatchString(pattern, path); ok {
			return key, item
		}
	}
	return path, nil
}

var placeholder = regexp.MustCompile(`\\\{[^/]*?\\\}`)

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// requireExercised fails for every documented response of an operation under
// prefix that no call triggered, unless allowed (key "METHOD /path status")
// carries a reason.
func (x *exerciser) requireExercised(prefixes []string, allowed map[string]string) {
	x.t.Helper()
	for _, o := range operations(x.doc) {
		if !slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(o.Path, p) }) {
			continue
		}
		for status := range o.Op.Responses.Map() {
			key := o.key() + " " + status
			if reason, ok := allowed[key]; ok {
				if reason == "" {
					x.t.Errorf("%s: allowed without a reason", key)
				}
				if x.seen[key] {
					x.t.Errorf("%s: is on the allowlist but was exercised; remove it", key)
				}
				continue
			}
			if !x.seen[key] {
				x.t.Errorf("documented response never exercised: %s", key)
			}
		}
	}
}

func isRouteError(err, target error) bool {
	var re *routers.RouteError
	return errors.As(err, &re) && re.Reason == target.Error()
}
