package objects

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/astralp2p/astral-go/astral"
)

// newFetchModule returns a tracking module whose node answers Identity and whose group local has one leaf.
func newFetchModule(t *testing.T) *Module {
	t.Helper()

	mod := newTrackingModule(t)
	mod.node = &identityNode{id: astral.GenerateIdentity()}
	addLocalLeaf(t, mod, "fetched")
	return mod
}

// fetchScanCount returns how many objects the repository named repo holds.
func fetchScanCount(t *testing.T, mod *Module, repo string) int {
	t.Helper()

	ch, err := mod.GetRepository(repo).Scan(astral.NewContext(nil), false)
	if err != nil {
		t.Fatalf("scan %v: %v", repo, err)
	}
	n := 0
	for range ch {
		n++
	}
	return n
}

// TestIsURL_AcceptsOnlyHTTPAndHTTPS: only a string that starts with http:// or https:// is a URL.
func TestIsURL_AcceptsOnlyHTTPAndHTTPS(t *testing.T) {
	for addr, want := range map[string]bool{
		"https://a/b":      true,
		"http://a":         true,
		"ftp://a":          false,
		"xhttp://a":        false,
		"astral://node/q":  false,
		"http:/a":          false,
		"":                 false,
		" https://a":       false,
		"httpsx://a/b":     false,
		"data:text/plain,": false,
	} {
		if got := isURL(addr); got != want {
			t.Errorf("isURL(%q) = %v; want %v", addr, got, want)
		}
	}
}

// TestIsARL_AcceptsOnlyTheAstralScheme: only a string that starts with astral:// is an ARL.
func TestIsARL_AcceptsOnlyTheAstralScheme(t *testing.T) {
	for addr, want := range map[string]bool{
		"astral://node/q": true,
		"astral://":       true,
		"https://a":       false,
		"astral:/node":    false,
		"xastral://a":     false,
		"":                false,
	} {
		if got := isARL(addr); got != want {
			t.Errorf("isARL(%q) = %v; want %v", addr, got, want)
		}
	}
}

// TestFetch_RejectsAnUnsupportedScheme: an address that is neither a URL nor an ARL fails and stores nothing.
func TestFetch_RejectsAnUnsupportedScheme(t *testing.T) {
	mod := newFetchModule(t)

	id, err := mod.fetch("ftp://host/x")

	if id != nil || err == nil || err.Error() != "scheme not supported" {
		t.Fatalf("fetch = (%v, %v); want (nil, scheme not supported)", id, err)
	}
	if n := fetchScanCount(t, mod, "fetched"); n != 0 {
		t.Fatalf("the leaf holds %v objects; want 0", n)
	}
}

// TestFetch_ReturnsTheARLParseError: an ARL that does not parse fails before any routing.
func TestFetch_ReturnsTheARLParseError(t *testing.T) {
	mod := newFetchModule(t)

	id, err := mod.fetch("astral://not-an-identity@target:query")

	if id != nil || err == nil {
		t.Fatalf("fetch = (%v, %v); want (nil, a parse error)", id, err)
	}
}

// TestFetchURL_StoresTheBodyInTheDefaultRepository: the body of a 200 response is committed to the
// default write repository and fetch returns the ID of the body.
func TestFetchURL_StoresTheBodyInTheDefaultRepository(t *testing.T) {
	cases := map[string]func(w http.ResponseWriter, body string){
		"known length": func(w http.ResponseWriter, body string) {
			w.Header().Set("Content-Length", "5")
			w.Write([]byte(body))
		},
		// why: a flush before the body makes the response chunked, so ContentLength is -1.
		"unknown length": func(w http.ResponseWriter, body string) {
			w.(http.Flusher).Flush()
			w.Write([]byte(body))
		},
	}

	for name, serve := range cases {
		t.Run(name, func(t *testing.T) {
			mod := newFetchModule(t)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				serve(w, "hello")
			}))
			t.Cleanup(srv.Close)
			want, err := astral.Resolve(strings.NewReader("hello"))
			if err != nil {
				t.Fatalf("resolve: %v", err)
			}

			id, err := mod.fetch(srv.URL + "/object")

			if err != nil {
				t.Fatalf("fetch: %v", err)
			}
			if id == nil || !id.IsEqual(want) {
				t.Fatalf("fetch id = %v; want %v", id, want)
			}
			expectContains(t, mod, "fetched", want, true)
		})
	}
}

// TestFetchURL_ReturnsTheRequestError: a URL nobody serves fails and commits nothing.
func TestFetchURL_ReturnsTheRequestError(t *testing.T) {
	mod := newFetchModule(t)
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close()

	id, err := mod.fetch(url + "/object")

	if id != nil || err == nil {
		t.Fatalf("fetch = (%v, %v); want (nil, a request error)", id, err)
	}
	if n := fetchScanCount(t, mod, "fetched"); n != 0 {
		t.Fatalf("the leaf holds %v objects; want 0", n)
	}
}

// TestFetchURL_AbortedBodyCommitsNothing: a response that ends before its Content-Length fails and
// the partial body is discarded.
func TestFetchURL_AbortedBodyCommitsNothing(t *testing.T) {
	mod := newFetchModule(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "10")
		w.Write([]byte("short"))
	}))
	t.Cleanup(srv.Close)

	id, err := mod.fetch(srv.URL + "/object")

	if id != nil || err == nil {
		t.Fatalf("fetch = (%v, %v); want (nil, an error)", id, err)
	}
	if n := fetchScanCount(t, mod, "fetched"); n != 0 {
		t.Fatalf("the leaf holds %v objects; want 0", n)
	}
}
