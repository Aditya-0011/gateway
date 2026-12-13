package oauth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestRedirectURIs(t *testing.T) {
	for uri, want := range map[string]bool{
		"https://claude.ai/api/mcp/auth_callback":            true,
		"http://localhost:3118/callback":                     true,
		"http://127.0.0.1/callback":                          true,
		"http://[::1]:9/cb":                                  true,
		"cursor://anysphere.cursor-retrieval/oauth/callback": true,
		"com.example.app:/oauth":                             true,
		"http://example.com/cb":                              false,
		"http://localhost.evil.example/cb":                   false,
		"https://user@example.com/cb":                        false,
		"https://example.com/cb#x":                           false,
		"https:///cb":                                        false,
		"javascript:alert(1)":                                false,
		"JavaScript:alert(1)":                                false,
		"data:text/html,x":                                   false,
		"java\nscript:alert(1)":                              false,
		"/relative":                                          false,
		"":                                                   false,
	} {
		if got := validRedirectURI(uri); got != want {
			t.Errorf("validRedirectURI(%q) = %v, want %v", uri, got, want)
		}
	}

	registered := []string{"http://localhost/callback", "http://127.0.0.1:1234/cb", "https://app.example/cb", "cursor://cb"}
	for uri, want := range map[string]bool{
		"http://localhost:3118/callback":       true,
		"http://127.0.0.1:9999/cb":             true,
		"https://app.example/cb":               true,
		"cursor://cb":                          true,
		"http://127.0.0.1:3118/callback":       false,
		"http://localhost:3118/other":          false,
		"http://localhost:3118/callback?x=1":   false,
		"https://app.example:8443/cb":          false,
		"https://app.example/cb/../evil":       false,
		"https://localhost:3118/callback":      false,
		"https://app.example.evil.example/cb":  false,
		"http://localhost:1@evil.com/callback": false,
	} {
		if got := matchRedirectURI(registered, uri); got != want {
			t.Errorf("matchRedirectURI(%q) = %v, want %v", uri, got, want)
		}
	}
}

func TestMetadataIDs(t *testing.T) {
	for id, want := range map[string]bool{
		"https://claude.ai/oauth/claude-code-client-metadata": true,
		"https://app.example:443/client.json":                 true,
		"https://app.example":                                 false,
		"https://app.example/":                                false,
		"https://app.example:8443/client.json":                false,
		"https://user:pw@app.example/client.json":             false,
		"https://app.example/a/../client.json":                false,
		"https://app.example/a/%2e%2e/client.json":            false,
		"https://app.example/client.json#x":                   false,
		"http://app.example/client.json":                      false,
	} {
		if got := validMetadataID(id); got != want {
			t.Errorf("validMetadataID(%q) = %v, want %v", id, got, want)
		}
	}
}

func TestPublicAddress(t *testing.T) {
	for ip, want := range map[string]bool{
		"160.79.104.10": true, "2606:4700::1111": true, "::ffff:1.1.1.1": true,
		"127.0.0.1": false, "10.0.0.5": false, "172.16.0.1": false, "192.168.1.1": false,
		"169.254.169.254": false, "100.64.0.1": false, "0.0.0.0": false, "255.255.255.255": false,
		"::1": false, "fe80::1": false, "fd00::1": false, "::ffff:10.0.0.5": false,
		"64:ff9b::a00:5": false, "2002:a00:5::": false, "224.0.0.1": false,
	} {
		if got := publicAddress(netip.MustParseAddr(ip)); got != want {
			t.Errorf("publicAddress(%s) = %v, want %v", ip, got, want)
		}
	}
}

func TestMetadataClientRefusesPrivateAddresses(t *testing.T) {
	hit := false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer srv.Close()
	for _, target := range []string{srv.URL, "https://localhost/x", "https://127.0.0.1/x", "https://[::1]/x", "https://10.0.0.1/x"} {
		_, err := newMetadataClient().Get(target)
		if err == nil || !strings.Contains(err.Error(), "address is not public") {
			t.Errorf("%s: %v", target, err)
		}
	}
	if hit {
		t.Fatal("a private server was reached")
	}
}

func TestFetchMetadata(t *testing.T) {
	var body string
	code := http.StatusOK
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if code == http.StatusFound {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	client := srv.Client()
	client.CheckRedirect = newMetadataClient().CheckRedirect
	s := &Server{http: client}
	id := srv.URL + "/client.json"
	good := `{"client_id":"` + id + `","client_name":" Claude‮\n Code ","redirect_uris":["http://localhost/callback"],"token_endpoint_auth_method":"none"}`

	body = good
	got, err := s.fetchMetadata(context.Background(), id)
	if err != nil || got.Name != "Claude Code" || got.ID != id || len(got.RedirectURIs) != 1 {
		t.Fatalf("got %+v, err %v", got, err)
	}
	for name, bad := range map[string]string{
		"other id":      strings.Replace(good, "client.json", "other.json", 1),
		"secret client": strings.Replace(good, `"none"`, `"client_secret_post"`, 1),
		"bad redirect":  strings.Replace(good, "http://localhost/callback", "javascript:alert(1)", 1),
		"no redirects":  `{"client_id":"` + id + `"}`,
		"not json":      "<html>",
		"too large":     good + strings.Repeat(" ", maxMetadataBytes),
	} {
		body = bad
		if _, err := s.fetchMetadata(context.Background(), id); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	body = good
	for _, code = range []int{http.StatusFound, http.StatusNotFound} {
		if _, err := s.fetchMetadata(context.Background(), id); err == nil {
			t.Errorf("status %d was accepted", code)
		}
	}
}
