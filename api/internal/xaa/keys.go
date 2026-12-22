package xaa

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/lestrrat-go/jwx/v2/jwk"
)

const (
	keysTTL = time.Hour
	// maxStaleKeys bounds how long a known key keeps working while its
	// publisher is unreachable, so a key the IdP withdrew does not live forever.
	maxStaleKeys    = 24 * time.Hour
	minKeysRefresh  = time.Minute
	maxDocumentSize = 64 << 10
	fetchTimeout    = 5 * time.Second
)

var (
	errUnknownKey = errors.New("signing key not found")
	// errKeysUnavailable: the keys could not be fetched (network, 5xx, bad
	// document). Transient, so it maps to temporarily_unavailable, not to a
	// permanent invalid_client/invalid_grant.
	errKeysUnavailable = errors.New("signing keys unavailable")
)

// keySource resolves signing keys published behind a metadata document: an
// issuer's openid-configuration (idField "issuer") or a client's CIMD
// (idField "client_id"). The document URL is fixed by configuration, never by
// the request, and the document must name itself in idField.
type keySource struct {
	docURL     string
	idField    string
	expectedID string
	client     *http.Client

	mu        sync.Mutex
	set       jwk.Set
	fetched   time.Time // last successful fetch
	attempted time.Time // last fetch, successful or not
	lastErr   error
}

func newKeySource(docURL, idField, expectedID string, client *http.Client) *keySource {
	return &keySource{docURL: docURL, idField: idField, expectedID: expectedID, client: client}
}

// key returns the key with the given kid, refetching on expiry or on an
// unknown kid. Fetches, failed ones included, happen at most once a minute, so
// a stream of bogus kids or an unreachable IdP cannot turn every request into
// an outbound call.
func (s *keySource) key(ctx context.Context, kid string, now time.Time) (jwk.Key, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var cached jwk.Key
	found := false
	if s.set != nil {
		cached, found = s.set.LookupKeyID(kid)
		if found && now.Sub(s.fetched) < keysTTL {
			return cached, nil
		}
	}
	if !s.attempted.IsZero() && now.Sub(s.attempted) < minKeysRefresh {
		switch {
		case found && now.Sub(s.fetched) < maxStaleKeys:
			return cached, nil
		case s.lastErr != nil:
			// The last refresh failed: the kid may be a rotated key we could not
			// fetch, so this is transient, not an unknown key.
			return nil, s.lastErr
		default:
			return nil, errUnknownKey
		}
	}

	s.attempted = now
	set, err := s.fetch(ctx)
	if err != nil {
		err = fmt.Errorf("%w: %v", errKeysUnavailable, err)
		s.lastErr = err
		if found && now.Sub(s.fetched) < maxStaleKeys { // ride out a short outage
			return cached, nil
		}
		return nil, err
	}
	s.set, s.fetched, s.lastErr = set, now, nil

	k, ok := set.LookupKeyID(kid)
	if !ok {
		return nil, errUnknownKey
	}
	return k, nil
}

func (s *keySource) fetch(ctx context.Context) (jwk.Set, error) {
	var doc map[string]json.RawMessage
	if err := getJSON(ctx, s.client, s.docURL, &doc); err != nil {
		return nil, fmt.Errorf("metadata document: %w", err)
	}

	var id string
	if err := json.Unmarshal(doc[s.idField], &id); err != nil || !sameIdentifier(id, s.expectedID) {
		return nil, fmt.Errorf("metadata document %s is %q, want %q", s.idField, id, s.expectedID)
	}

	if inline, ok := doc["jwks"]; ok && len(inline) > 0 && string(inline) != "null" {
		return jwk.Parse(inline)
	}

	var jwksURI string
	if err := json.Unmarshal(doc["jwks_uri"], &jwksURI); err != nil || jwksURI == "" {
		return nil, errors.New("metadata document has no jwks_uri")
	}
	if u, err := url.Parse(jwksURI); err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("jwks_uri %q is not an https URL", jwksURI)
	}

	var raw json.RawMessage
	if err := getJSON(ctx, s.client, jwksURI, &raw); err != nil {
		return nil, fmt.Errorf("jwks: %w", err)
	}
	return jwk.Parse(raw)
}

// sameIdentifier compares issuer-like URLs ignoring a trailing slash, which an
// operator may add or drop when copying one into the config.
func sameIdentifier(a, b string) bool {
	return strings.TrimRight(a, "/") == strings.TrimRight(b, "/")
}

func getJSON(ctx context.Context, client *http.Client, target string, out interface{}) error {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: HTTP %d", target, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDocumentSize+1))
	if err != nil {
		return err
	}
	if len(body) > maxDocumentSize {
		return fmt.Errorf("GET %s: response over %d bytes", target, maxDocumentSize)
	}
	return json.Unmarshal(body, out)
}

// newPublicHTTPClient fetches only from public addresses, without following
// redirects. The URLs it is given are fixed or come from documents behind
// fixed URLs, but a jwks_uri is still remote data: this keeps it off the
// cluster network and the metadata server.
func newPublicHTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: fetchTimeout, Control: denyNonPublic}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = dialer.DialContext
	return &http.Client{
		Timeout:   fetchTimeout,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// denyNonPublic runs after DNS resolution, on the address actually dialed, so
// DNS rebinding cannot slip a private address past it.
func denyNonPublic(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil || !isPublicIP(ip) {
		return fmt.Errorf("refusing to connect to non-public address %s", host)
	}
	return nil
}

var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

func isPublicIP(ip net.IP) bool {
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !cgnat.Contains(ip)
}
