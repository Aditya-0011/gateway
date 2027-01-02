package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
	"unicode"

	"gateway/db"

	"github.com/Aditya-0011/infra-common/contracts/go/auth"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	metadataTimeout  = 5 * time.Second
	maxMetadataBytes = 64 << 10
	maxClientID      = 512
	maxNameLength    = 60
	maxRedirectURIs  = 20
	defaultName      = "MCP client"
)

var (
	errUnknownClient = errors.New("unknown client")
	errBadMetadata   = errors.New("client metadata document could not be used")

	globalUnicast = netip.MustParsePrefix("2000::/3")
	reserved      = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("192.88.99.0/24"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("2001::/23"),
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("2002::/16"),
		netip.MustParsePrefix("3fff::/20"),
	}
)

type client struct {
	ID           string   `json:"client_id"`
	Name         string   `json:"client_name"`
	RedirectURIs []string `json:"redirect_uris"`
}

func isMetadataID(id string) bool { return strings.HasPrefix(id, "https://") }

func validMetadataID(id string) bool {
	u, err := url.Parse(id)
	if err != nil || len(id) > maxClientID || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.Contains(id, "#") {
		return false
	}
	if port := u.Port(); port != "" && port != "443" {
		return false
	}
	if u.Path == "" || u.Path == "/" {
		return false
	}
	for segment := range strings.SplitSeq(u.Path, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

func publicAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || (ip.Is6() && !globalUnicast.Contains(ip)) {
		return false
	}
	for _, prefix := range reserved {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

func newMetadataClient() *http.Client {
	dialer := &net.Dialer{
		Timeout: metadataTimeout,
		Control: func(_, address string, _ syscall.RawConn) error {
			target, err := netip.ParseAddrPort(address)
			if err != nil {
				return err
			}
			if target.Port() != 443 || !publicAddress(target.Addr()) {
				return errors.New("address is not public")
			}
			return nil
		},
	}
	return &http.Client{
		Timeout: metadataTimeout,
		Transport: &http.Transport{
			DialContext:            dialer.DialContext,
			DisableKeepAlives:      true,
			ForceAttemptHTTP2:      true,
			TLSHandshakeTimeout:    metadataTimeout,
			MaxResponseHeaderBytes: maxMetadataBytes,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (s *Server) lookup(ctx context.Context, id string) (client, error) {
	if !isMetadataID(id) {
		return s.registered(ctx, id)
	}
	if !validMetadataID(id) {
		return client{}, errUnknownClient
	}

	var cached client
	err := s.store.GetClientMetadata(ctx, id, &cached)
	if err == nil {
		return cached, nil
	}
	if !errors.Is(err, db.ErrNotFound) {
		slog.LogAttrs(ctx, slog.LevelWarn, "reading cached client metadata", slog.Any("error", err))
	}

	fetched, err := s.fetchMetadata(ctx, id)
	if err != nil {
		slog.LogAttrs(ctx, slog.LevelWarn, "fetching client metadata", slog.String("client", id), slog.Any("error", err))
		return client{}, errBadMetadata
	}
	if err := s.store.CacheClientMetadata(ctx, id, fetched); err != nil {
		slog.LogAttrs(ctx, slog.LevelWarn, "caching client metadata", slog.Any("error", err))
	}
	return fetched, nil
}

func (s *Server) registered(ctx context.Context, id string) (client, error) {
	if id == "" || len(id) > maxClientID {
		return client{}, errUnknownClient
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	res, err := s.auth.GetOAuthClient(ctx, &auth.GetOAuthClientRequest{ClientId: id})
	if code := status.Code(err); code == codes.Unauthenticated || code == codes.InvalidArgument {
		return client{}, errUnknownClient
	}
	if err != nil {
		return client{}, err
	}
	return client{ID: id, Name: res.GetName(), RedirectURIs: res.GetRedirectUris()}, nil
}

func (s *Server) fetchMetadata(ctx context.Context, id string) (client, error) {
	ctx, cancel := context.WithTimeout(ctx, metadataTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, id, nil)
	if err != nil {
		return client{}, err
	}
	req.Header.Set("Accept", "application/json")
	res, err := s.http.Do(req)
	if err != nil {
		return client{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return client{}, fmt.Errorf("status %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxMetadataBytes+1))
	if err != nil {
		return client{}, err
	}
	if len(body) > maxMetadataBytes {
		return client{}, errors.New("document is too large")
	}

	var doc struct {
		client
		AuthMethod string `json:"token_endpoint_auth_method"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return client{}, err
	}
	if doc.ID != id {
		return client{}, errors.New("client_id does not match the document's URL")
	}
	if doc.AuthMethod != "" && doc.AuthMethod != "none" {
		return client{}, fmt.Errorf("unsupported token_endpoint_auth_method %q", doc.AuthMethod)
	}
	if !validRedirectURIs(doc.RedirectURIs) {
		return client{}, errors.New("invalid redirect_uris")
	}
	doc.Name = cleanName(doc.Name)
	return doc.client, nil
}

func validRedirectURIs(uris []string) bool {
	if len(uris) == 0 || len(uris) > maxRedirectURIs {
		return false
	}
	for _, uri := range uris {
		if !validRedirectURI(uri) {
			return false
		}
	}
	return true
}

func cleanName(name string) string {
	name = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case !unicode.IsPrint(r):
			return -1
		default:
			return r
		}
	}, strings.ToValidUTF8(name, ""))
	runes := []rune(strings.Join(strings.Fields(name), " "))
	if len(runes) > maxNameLength {
		runes = runes[:maxNameLength]
	}
	if name = strings.TrimSpace(string(runes)); name == "" {
		return defaultName
	}
	return name
}
