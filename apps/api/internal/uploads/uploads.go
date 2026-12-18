// Package uploads serves /api/v1/uploads: images sent by staff, stored on the
// local file system under a name the server makes up, and read back by id.
//
// The client's file name and the part's Content-Type are never used: the type
// comes from the first bytes of the content, and the stored name is
// `<upload id>.<extension of that type>`. No route takes a path or a file
// name, so a request cannot name a file other than through a row's id.
package uploads

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/auth"
	"github.com/amornnan19/backroom/apps/api/internal/dbgen"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
)

const basePath = "/api/v1/uploads"

const (
	// MaxFileBytes is the largest file accepted: 5 MiB of content.
	MaxFileBytes = 5 << 20
	// maxBodyBytes caps the whole request: the file plus the multipart framing.
	maxBodyBytes = MaxFileBytes + 64<<10
	sniffBytes   = 512 // what http.DetectContentType looks at
	copyChunk    = 32 << 10
)

// uploadReadTimeout is how long one upload may take to arrive, and
// contentWriteTimeout how long a read of one may take to leave. They replace
// the server-wide ReadTimeout and WriteTimeout, which are too short for a 5 MiB
// file over a slow link, for these two routes only. A test shortens the first
// through the Handler, so tests running in parallel do not share it.
const (
	uploadReadTimeout   = 2 * time.Minute
	contentWriteTimeout = 2 * time.Minute
)

// tempPrefix starts the name of a file that is still being written; New
// removes the ones a crash left behind once they are tempMaxAge old.
const (
	tempPrefix = ".upload-"
	tempMaxAge = time.Hour
)

const (
	msgRequired = "is required"
	msgTooLarge = "is too large"
	msgBadType  = "must be a JPEG, PNG or WebP image"
)

// extensions maps the accepted types, as http.DetectContentType names them,
// to the extension of the stored file.
var extensions = map[string]string{
	"image/jpeg": "jpg",
	"image/png":  "png",
	"image/webp": "webp",
}

// ContentURL is the path an upload is read from.
func ContentURL(id uuid.UUID) string { return basePath + "/" + id.String() + "/content" }

// Handler serves the uploads routes.
type Handler struct {
	pool *pgxpool.Pool
	log  *slog.Logger
	dir  string

	readTimeout time.Duration // uploadReadTimeout unless SetReadTimeout changed it

	// staffID names who uploads; a test replaces it.
	staffID func(context.Context) (uuid.UUID, bool)
}

// New returns a Handler that stores files in dir. The directory is created
// (mode 0750) and a file is written to it and removed again, so a directory
// that cannot be used stops the process at start-up instead of failing the
// first upload. pool and log must not be nil.
func New(pool *pgxpool.Pool, log *slog.Logger, dir string) (*Handler, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create the upload directory %q: %w", dir, err)
	}
	probe, err := os.CreateTemp(dir, ".probe-*")
	if err != nil {
		return nil, fmt.Errorf("write to the upload directory %q: %w", dir, err)
	}
	_ = probe.Close()
	if err := os.Remove(probe.Name()); err != nil {
		return nil, fmt.Errorf("clean the upload directory %q: %w", dir, err)
	}
	h := &Handler{pool: pool, log: log, dir: dir, readTimeout: uploadReadTimeout, staffID: func(ctx context.Context) (uuid.UUID, bool) {
		id, ok := auth.FromContext(ctx)
		return id.StaffID, ok
	}}
	h.sweepTemp()
	return h, nil
}

// sweepTemp removes temporary files older than tempMaxAge, left by a process
// that stopped in the middle of an upload. A failure is logged without the name
// and is never fatal.
func (h *Handler) sweepTemp() {
	entries, err := os.ReadDir(h.dir)
	if err != nil {
		h.log.Warn("could not list the upload directory to remove old temporary files")
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), tempPrefix) {
			continue
		}
		info, err := e.Info()
		if err != nil || time.Since(info.ModTime()) <= tempMaxAge {
			continue
		}
		if err := os.Remove(filepath.Join(h.dir, e.Name())); err != nil {
			h.log.Warn("could not remove an old temporary upload file")
		}
	}
}

// SetReadTimeout replaces how long one upload may take to arrive. It is for
// tests, which cannot wait the 2 minutes of the default.
func (h *Handler) SetReadTimeout(d time.Duration) { h.readTimeout = d }

// Register adds the routes to r, each behind authenticated (in cmd/api,
// (*auth.Handler).Authenticated).
func (h *Handler) Register(r *httpx.Router, authenticated func(http.Handler) http.Handler) {
	route := func(method, path string, fn httpx.HandlerFunc) {
		r.Handle(method, path, authenticated(httpx.Handle(h.log, fn)))
	}
	// TODO(#21, #22): any signed-in staff member may upload and read any
	// upload until roles arrive.
	route(http.MethodPost, basePath, h.create)
	route(http.MethodGet, basePath+"/{id}/content", h.content)
}

type uploadData struct {
	ID        uuid.UUID `json:"id"`
	Mime      string    `json:"mime"`
	Size      int64     `json:"size"`
	URL       string    `json:"url"`
	CreatedAt time.Time `json:"created_at"`
}

func fileError(msg string) error {
	return httpx.Validation(map[string][]string{"file": {msg}})
}

// create answers `POST /uploads`: it streams the first `file` part to a
// temporary file in the upload directory, counting bytes and checking the type
// from the first 512, then renames it to its final name and inserts the row.
// No transaction or connection is held while the body is read. Every failure
// removes what was written.
func (h *Handler) create(w http.ResponseWriter, r *http.Request) error {
	if err := http.NewResponseController(w).SetReadDeadline(time.Now().Add(h.readTimeout)); err != nil {
		return httpx.Internal(err)
	}
	staff, ok := h.staffID(r.Context())
	if !ok {
		return httpx.Unauthorized()
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	reader, err := r.MultipartReader()
	if err != nil {
		return fileError(msgRequired) // not multipart, or no boundary
	}
	var content *bufio.Reader
	for content == nil {
		part, err := reader.NextPart()
		if err != nil {
			return h.readError(r, err)
		}
		if part.FormName() == "file" {
			content = bufio.NewReaderSize(part, sniffBytes)
		}
	}

	head, err := content.Peek(sniffBytes)
	if err != nil && !errors.Is(err, io.EOF) {
		return h.readError(r, err)
	}
	if len(head) == 0 {
		return fileError(msgRequired)
	}
	mime := http.DetectContentType(head)
	ext, ok := extensions[mime]
	if !ok {
		return fileError(msgBadType)
	}

	id, err := uuid.NewV7()
	if err != nil {
		return httpx.Internal(err)
	}
	tmp, err := os.CreateTemp(h.dir, tempPrefix+"*")
	if err != nil {
		return httpx.Internal(err)
	}
	final := filepath.Join(h.dir, id.String()+"."+ext)
	stored := false
	defer func() {
		if !stored {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()

	var size int64
	buf := make([]byte, copyChunk)
	for {
		n, rerr := content.Read(buf)
		if n > 0 {
			size += int64(n)
			if size > MaxFileBytes {
				return fileError(msgTooLarge)
			}
			if _, err := tmp.Write(buf[:n]); err != nil {
				return httpx.Internal(err)
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return h.readError(r, rerr)
		}
	}
	if err := tmp.Sync(); err != nil {
		return httpx.Internal(err)
	}
	if err := tmp.Close(); err != nil {
		return httpx.Internal(err)
	}
	if err := os.Rename(tmp.Name(), final); err != nil {
		return httpx.Internal(err)
	}
	stored = true

	row, err := dbgen.New(h.pool).InsertUpload(r.Context(), dbgen.InsertUploadParams{
		ID: id, Path: filepath.Base(final), Mime: mime, Size: size, StaffID: staff,
	})
	if err != nil {
		if rmErr := os.Remove(final); rmErr != nil {
			h.log.Error("could not remove the file of a failed upload", "upload_id", id, "request_id", httpx.RequestID(r.Context()))
		}
		return err
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"data": uploadData{
		ID: row.ID, Mime: row.Mime, Size: row.Size, URL: ContentURL(row.ID), CreatedAt: row.CreatedAt.UTC(),
	}})
	return nil
}

// readError turns a failed read of the request body into the answer: the cap
// is `is too large`, a read that outlived uploadReadTimeout is a 408, a client that went away is left to httpx.Handle, and
// anything else (a body that is not a well-formed multipart message, or has no
// `file` part) is `is required`.
func (h *Handler) readError(r *http.Request, err error) error {
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		return fileError(msgTooLarge)
	case errors.Is(err, os.ErrDeadlineExceeded):
		return httpx.New(http.StatusRequestTimeout, "request timeout")
	case r.Context().Err() != nil:
		return r.Context().Err()
	}
	return fileError(msgRequired)
}

// content answers `GET /uploads/{id}/content`. The file is the row's stored
// name joined to the upload directory, and only after the name is checked to be
// a bare file name.
func (h *Handler) content(w http.ResponseWriter, r *http.Request) error {
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(contentWriteTimeout)); err != nil {
		return httpx.Internal(err)
	}
	raw := r.PathValue("id")
	id, err := uuid.Parse(raw)
	if err != nil || len(raw) != 36 {
		return httpx.NotFound()
	}
	row, err := dbgen.New(h.pool).GetUpload(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.NotFound()
	}
	if err != nil {
		return err
	}
	if row.Path != filepath.Base(row.Path) || row.Path == "." || row.Path == ".." {
		return httpx.Internal(errors.New("an upload row holds a path that is not a bare file name"))
	}
	f, err := os.Open(filepath.Join(h.dir, row.Path))
	if errors.Is(err, fs.ErrNotExist) {
		h.log.Error("the file of an upload is missing", "upload_id", id, "request_id", httpx.RequestID(r.Context()))
		return httpx.NotFound()
	}
	if err != nil {
		return httpx.Internal(err)
	}
	defer f.Close()

	hdr := w.Header()
	hdr.Set("Content-Type", row.Mime)
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	hdr.Set("Content-Disposition", "inline")
	hdr.Set("Cross-Origin-Resource-Policy", "same-origin")
	hdr.Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeContent(w, r, "", row.CreatedAt, f)
	return nil
}
