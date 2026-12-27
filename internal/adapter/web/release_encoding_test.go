package web

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReleaseEncoding(t *testing.T) {
	body := strings.Repeat("release", 1000)
	get := func(accept, tag string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/api/releases", nil)
		r.Header.Set("Accept-Encoding", accept)
		r.Header.Set("If-None-Match", tag)
		w := httptest.NewRecorder()
		writeReleaseJSON(w, r, body)
		return w
	}
	plain := get("br, gzip;q=0", "")
	if plain.Header().Get("Content-Encoding") != "" || plain.Body.Len() < 4096 {
		t.Fatal("identity expected")
	}
	z := get("br, gzip;q=0.8", "")
	if z.Header().Get("Content-Encoding") != "gzip" || z.Header().Get("Vary") != "Accept-Encoding" || z.Header().Get("ETag") != plain.Header().Get("ETag") {
		t.Fatal(z.Header())
	}
	rd, err := gzip.NewReader(z.Body)
	if err != nil {
		t.Fatal(err)
	}
	defer rd.Close()
	b, err := io.ReadAll(rd)
	if err != nil || !bytes.Equal(b, plain.Body.Bytes()) {
		t.Fatal("gzip round trip", err)
	}
	if cached := get("gzip", plain.Header().Get("ETag")); cached.Code != 304 || cached.Body.Len() != 0 {
		t.Fatal(cached.Code)
	}
}
