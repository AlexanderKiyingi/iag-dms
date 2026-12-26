package objectstore

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// uploaded is a file the way a handler gets it from a multipart form.
func uploaded(t *testing.T, body string) multipart.File {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, _ := w.CreateFormFile("file", "photo.png")
	_, _ = io.WriteString(part, body)
	_ = w.Close()
	req := httptest.NewRequest(http.MethodPost, "/", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	f, _, err := req.FormFile("file")
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// S3 refuses a PUT that does not say how long it is (411).
func TestPutSendsTheSizeOfAnUploadedFile(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength < 0 {
			w.WriteHeader(http.StatusLengthRequired)
			return
		}
		b, _ := io.ReadAll(r.Body)
		got = string(b)
	}))
	defer srv.Close()
	s := NewS3Store(strings.TrimPrefix(srv.URL, "http://"), "auto", "bucket", "key", "secret", false)

	for name, r := range map[string]func() io.Reader{
		"uploaded file": func() io.Reader { return uploaded(t, "hello") },
		"empty upload":  func() io.Reader { return uploaded(t, "") },
		"part read": func() io.Reader {
			f := uploaded(t, "xxhello")
			_, _ = io.CopyN(io.Discard, f, 2)
			return f
		},
		"bytes": func() io.Reader { return strings.NewReader("hello") },
	} {
		want := "hello"
		if name == "empty upload" {
			want = ""
		}
		got = "nothing"
		n, err := s.Put("att/x/photo.png", "image/png", r())
		if err != nil || got != want || n != int64(len(want)) {
			t.Errorf("%s: stored %q, %d bytes, %v; want %q", name, got, n, err, want)
		}
	}
}
