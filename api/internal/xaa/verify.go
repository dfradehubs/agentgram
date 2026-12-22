package xaa

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lestrrat-go/jwx/v2/jwa"
	"github.com/lestrrat-go/jwx/v2/jws"
	"github.com/lestrrat-go/jwx/v2/jwt"
	"github.com/redis/go-redis/v9"
)

const (
	clockSkew = 60 * time.Second
	// maxAssertionLifetime bounds how long a jti has to be remembered. Claude's
	// assertions live under a minute; Keycloak's own cap for this grant is 5.
	maxAssertionLifetime = 5 * time.Minute
)

// errReplayUnavailable means the single-use check could not run. The spec
// says to reject then, and it is our fault, not the client's.
var errReplayUnavailable = errors.New("replay check unavailable")

type clock func() time.Time

func (c clock) Now() time.Time { return c() }

// verifySigned checks the signature of raw with a key from src, allowing only
// ES256 and RS256 (never none or HMAC), and validates the standard time claims
// with the allowed skew. typ, when not empty, must match the header.
func verifySigned(ctx context.Context, raw string, src *keySource, typ string, now time.Time, opts ...jwt.ValidateOption) (jwt.Token, error) {
	msg, err := jws.Parse([]byte(raw))
	if err != nil {
		return nil, fmt.Errorf("not a JWS: %w", err)
	}
	if len(msg.Signatures()) != 1 {
		return nil, errors.New("want exactly one signature")
	}
	headers := msg.Signatures()[0].ProtectedHeaders()

	alg := headers.Algorithm()
	if alg != jwa.ES256 && alg != jwa.RS256 {
		return nil, fmt.Errorf("algorithm %q not allowed", alg)
	}
	if typ != "" && !strings.EqualFold(headers.Type(), typ) {
		return nil, fmt.Errorf("typ %q, want %q", headers.Type(), typ)
	}
	if headers.KeyID() == "" {
		return nil, errors.New("missing kid")
	}

	key, err := src.key(ctx, headers.KeyID(), now)
	if err != nil {
		return nil, fmt.Errorf("resolve key: %w", err)
	}

	validate := append([]jwt.ValidateOption{
		jwt.WithClock(clock(func() time.Time { return now })),
		jwt.WithAcceptableSkew(clockSkew),
		jwt.WithRequiredClaim(jwt.ExpirationKey),
		jwt.WithRequiredClaim(jwt.JwtIDKey),
	}, opts...)

	// Signature only here; claims are validated below against our clock.
	tok, err := jwt.Parse([]byte(raw), jwt.WithKey(alg, key), jwt.WithValidate(false))
	if err != nil {
		return nil, fmt.Errorf("signature: %w", err)
	}
	if err := jwt.Validate(tok, validate...); err != nil {
		return nil, fmt.Errorf("claims: %w", err)
	}
	if tok.Expiration().Sub(now) > maxAssertionLifetime {
		return nil, fmt.Errorf("expires in %s, over the %s limit", tok.Expiration().Sub(now).Round(time.Second), maxAssertionLifetime)
	}
	return tok, nil
}

// replayCache records each jti once per issuer until the token it belongs to
// has expired (plus skew), the window in which it could be presented again.
type replayCache struct {
	rdb *redis.Client
}

// firstUse marks jti as used. The returned release undoes it, for a request
// that fails afterwards for a transient reason, so the client can retry it.
func (c replayCache) firstUse(ctx context.Context, kind, issuer, jti string, exp, now time.Time) (func(), error) {
	sum := sha256.Sum256([]byte(issuer + "\x00" + jti))
	key := "xaa:jti:" + kind + ":" + hex.EncodeToString(sum[:])
	ttl := exp.Add(clockSkew).Sub(now)
	if ttl < time.Second {
		ttl = time.Second
	}

	ok, err := c.rdb.SetNX(ctx, key, 1, ttl).Result()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errReplayUnavailable, err)
	}
	if !ok {
		return nil, errors.New("jti already used")
	}
	return func() {
		// Detached from the request: it runs because that request failed.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = c.rdb.Del(ctx, key).Err()
	}, nil
}

// singleAudience returns aud when it holds exactly one value (string or
// one-element array, which jwx normalises to the same thing).
func singleAudience(tok jwt.Token) (string, bool) {
	aud := tok.Audience()
	if len(aud) != 1 {
		return "", false
	}
	return aud[0], true
}

func containsAudience(tok jwt.Token, want ...string) bool {
	for _, a := range tok.Audience() {
		for _, w := range want {
			if a == w {
				return true
			}
		}
	}
	return false
}

func stringClaim(tok jwt.Token, name string) string {
	v, ok := tok.Get(name)
	if !ok {
		return ""
	}
	s, _ := v.(string)
	return s
}

// emailAllowed reports whether email belongs to one of the allowed domains.
func emailAllowed(email string, domains []string) bool {
	at := strings.LastIndex(email, "@")
	if at <= 0 || at == len(email)-1 {
		return false
	}
	domain := strings.ToLower(email[at+1:])
	for _, d := range domains {
		if domain == strings.ToLower(strings.TrimSpace(d)) {
			return true
		}
	}
	return false
}
