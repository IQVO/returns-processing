package http

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

var errFuzzInvalid = errors.New("fuzz: invalid")

// fuzzPathRequest is a request whose chi route context carries one raw (still percent-encoded) path parameter.
func fuzzPathRequest(name, raw string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	rc := chi.NewRouteContext()
	rc.URLParams.Add(name, raw)
	return r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rc))
}

// FuzzIDParam: any raw path segment never panics idParam; an accepted id is the unescaped segment and satisfies the
// OpenAPI shape (1..64 bytes, no space, tab, slash or NUL); every refusal is the caller's error.
func FuzzIDParam(f *testing.F) {
	for _, s := range []string{"rma-1", "", "a%20b", "a%2Fb", "a%00b", "%zz", "%", strings.Repeat("x", 64), strings.Repeat("x", 65), "a b"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		id, err := idParam(fuzzPathRequest("rmaId", raw), "rmaId", errFuzzInvalid)
		if err != nil {
			if !errors.Is(err, errFuzzInvalid) {
				t.Fatalf("idParam(%q): untyped refusal %v", raw, err)
			}
			return
		}
		want, uerr := url.PathUnescape(raw)
		if uerr != nil || id != want {
			t.Fatalf("idParam(%q) = %q, want the unescaped segment %q (%v)", raw, id, want, uerr)
		}
		if id == "" || len(id) > maxIDLen || strings.ContainsAny(id, " \t/\x00") {
			t.Fatalf("idParam(%q) accepted the ill-shaped id %q", raw, id)
		}
	})
}

// FuzzNumericPathParams: lineNo and version are accepted exactly when they are base-10 integers >= 1 (lineNo within
// int32); an accepted value prints back to a number equal to the text; every refusal is errMalformedRequest.
func FuzzNumericPathParams(f *testing.F) {
	for _, s := range []string{"1", "0", "-1", "+3", "007", "2147483647", "2147483648", "9223372036854775807", "9223372036854775808", "", "1e3", "0x10", " 1"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		n, err := lineNoParam(fuzzPathRequest("lineNo", raw))
		want, perr := strconv.ParseInt(raw, 10, 32)
		if (err == nil) != (perr == nil && want >= 1) || (err == nil && int64(n) != want) || (err != nil && !errors.Is(err, errMalformedRequest)) {
			t.Fatalf("lineNoParam(%q) = %d, %v; ParseInt gives %d, %v", raw, n, err, want, perr)
		}
		v, err := versionParam(fuzzPathRequest("version", raw))
		want, perr = strconv.ParseInt(raw, 10, 64)
		if (err == nil) != (perr == nil && want >= 1) || (err == nil && v != want) || (err != nil && !errors.Is(err, errMalformedRequest)) {
			t.Fatalf("versionParam(%q) = %d, %v; ParseInt gives %d, %v", raw, v, err, want, perr)
		}
	})
}

// FuzzOrderRefParam: any raw query never panics orderRefParam; it accepts exactly a non-empty orderRef of at most 64
// bytes and returns it unchanged.
func FuzzOrderRefParam(f *testing.F) {
	for _, s := range []string{"orderRef=o-1", "orderRef=", "", "orderRef=a&orderRef=b", "orderRef=%zz", "orderRef=" + strings.Repeat("x", 65)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, rawQuery string) {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.URL.RawQuery = rawQuery
		got, err := orderRefParam(r)
		want := r.URL.Query().Get("orderRef")
		if (err == nil) != (want != "" && len(want) <= 64) || (err == nil && got != want) || (err != nil && !errors.Is(err, errMalformedRequest)) {
			t.Fatalf("orderRefParam(%q) = %q, %v; query says %q", rawQuery, got, err, want)
		}
	})
}

// FuzzValidIdempotencyKey: validKey accepts exactly 1..128 printable ASCII bytes (0x20-0x7E).
func FuzzValidIdempotencyKey(f *testing.F) {
	for _, s := range []string{"", "k", " ", "a\x7f", "é", "a\tb", strings.Repeat("k", 128), strings.Repeat("k", 129)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, key string) {
		want := key != "" && len(key) <= 128
		for i := 0; i < len(key); i++ {
			want = want && key[i] >= 0x20 && key[i] <= 0x7e
		}
		if got := validKey(key); got != want {
			t.Fatalf("validKey(%q) = %t, want %t", key, got, want)
		}
	})
}

// FuzzRejectNULGuard: for any path and body the guard never panics, answers 404 for a NUL in the path and 400 for a
// NUL in the body, and otherwise lets the request through with its body intact.
func FuzzRejectNULGuard(f *testing.F) {
	f.Add("/returns", []byte(`{"a":1}`))
	f.Add("/ret%00urns", []byte(``))
	f.Add("/returns", []byte("a\x00b"))
	f.Fuzz(func(t *testing.T, path string, body []byte) {
		if strings.ContainsAny(path, " \r\n\t\x7f") || !strings.HasPrefix(path, "/") {
			t.Skip() // not representable in a request line
		}
		u, err := url.ParseRequestURI(path)
		if err != nil {
			t.Skip()
		}
		var passed []byte
		h := rejectNUL(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b := make([]byte, len(body)+1)
			n, _ := r.Body.Read(b)
			passed = b[:n]
			w.WriteHeader(http.StatusNoContent)
		}))
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(body)))
		r.URL = u
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		switch {
		case strings.ContainsRune(u.Path, 0):
			if rec.Code != http.StatusNotFound {
				t.Fatalf("NUL in path %q: status %d, want 404", u.Path, rec.Code)
			}
		case strings.ContainsRune(string(body), 0):
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("NUL in body: status %d, want 400", rec.Code)
			}
		default:
			if rec.Code != http.StatusNoContent || string(passed) != string(body) {
				t.Fatalf("clean request: status %d, body %q -> %q", rec.Code, body, passed)
			}
		}
	})
}
