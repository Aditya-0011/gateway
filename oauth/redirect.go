package oauth

import (
	"net"
	"net/url"
	"slices"
	"strings"
)

const maxURILength = 2048

var blockedSchemes = []string{"javascript", "data", "vbscript", "file", "blob", "about", "filesystem", "view-source", "ws", "wss", "ftp", "mailto", "tel"}

func validRedirectURI(raw string) bool {
	if raw == "" || len(raw) > maxURILength || strings.ContainsFunc(raw, func(r rune) bool { return r <= ' ' || r == 0x7f || r == '\\' }) {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.User != nil || strings.Contains(raw, "#") {
		return false
	}
	switch u.Scheme {
	case "https":
		return u.Hostname() != ""
	case "http":
		return isLoopback(u.Hostname())
	default:
		return !slices.Contains(blockedSchemes, u.Scheme)
	}
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func matchRedirectURI(registered []string, raw string) bool {
	if !validRedirectURI(raw) {
		return false
	}
	if slices.Contains(registered, raw) {
		return true
	}
	want, err := url.Parse(raw)
	if err != nil || want.Scheme != "http" {
		return false
	}
	return slices.ContainsFunc(registered, func(candidate string) bool {
		got, err := url.Parse(candidate)
		return err == nil && got.Scheme == "http" && isLoopback(got.Hostname()) &&
			strings.EqualFold(got.Hostname(), want.Hostname()) &&
			got.EscapedPath() == want.EscapedPath() && got.RawQuery == want.RawQuery
	})
}

func describeRedirect(raw string) (kind, target string) {
	u, err := url.Parse(raw)
	if err != nil {
		return "web", raw
	}
	switch {
	case u.Scheme == "http":
		return "local", u.Host
	case u.Scheme == "https":
		return "web", u.Host
	default:
		return "app", u.Scheme + "://"
	}
}

func withQuery(raw string, params url.Values) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	query := u.RawQuery
	if query != "" {
		query += "&"
	}
	u.RawQuery = query + params.Encode()
	return u.String(), nil
}
