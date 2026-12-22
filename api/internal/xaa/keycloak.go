package xaa

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const keycloakTimeout = 10 * time.Second

var errUnknownUser = errors.New("no enabled user with that email")

// keycloakError is a 4xx from Keycloak's token endpoint: the exchange was
// refused, as opposed to Keycloak being unreachable.
type keycloakError struct {
	status int
	body   string
}

func (e *keycloakError) Error() string {
	return fmt.Sprintf("keycloak answered %d: %s", e.status, e.body)
}

// keycloak talks to one realm as the confidential client that owns both the
// JWT authorization grant and a service account with view-users/manage-users
// (to find users and link them to our IdP). The Admin API goes through the
// internal URL (public hosts often restrict it); the
// exchange goes through the public token endpoint, because Keycloak derives
// the audience it accepts from the URL the request arrives on.
type keycloak struct {
	baseURL      string
	exchangeURL  string
	realm        string
	clientID     string
	clientSecret string
	http         *http.Client

	mu         sync.Mutex
	adminToken string
	adminUntil time.Time
}

type tokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"`
	Scope       string `json:"scope,omitempty"`
}

func (k *keycloak) tokenURL() string {
	return k.baseURL + "/realms/" + url.PathEscape(k.realm) + "/protocol/openid-connect/token"
}

func (k *keycloak) adminURL(path string) string {
	return k.baseURL + "/admin/realms/" + url.PathEscape(k.realm) + path
}

// token posts a grant as this client (client_secret_basic).
func (k *keycloak) token(ctx context.Context, endpoint string, form url.Values) (tokenResponse, error) {
	var tok tokenResponse
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return tok, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.SetBasicAuth(url.QueryEscape(k.clientID), url.QueryEscape(k.clientSecret))

	status, body, err := k.do(req)
	if err != nil {
		return tok, err
	}
	if status >= 400 && status < 500 {
		const maxLogged = 300 // only for logs; Keycloak's error and description fit
		if len(body) > maxLogged {
			body = body[:maxLogged]
		}
		return tok, &keycloakError{status: status, body: body}
	}
	if status != http.StatusOK {
		return tok, fmt.Errorf("token endpoint: HTTP %d", status)
	}
	if err := json.Unmarshal([]byte(body), &tok); err != nil || tok.AccessToken == "" {
		return tok, fmt.Errorf("token endpoint: unusable response")
	}
	return tok, nil
}

// exchange trades agentgram's assertion for an access token of the user.
func (k *keycloak) exchange(ctx context.Context, assertion string) (tokenResponse, error) {
	return k.token(ctx, k.exchangeURL, url.Values{
		"grant_type": {grantTypeJWTBearer},
		"assertion":  {assertion},
	})
}

func (k *keycloak) admin(ctx context.Context) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.adminToken != "" && time.Now().Before(k.adminUntil) {
		return k.adminToken, nil
	}

	tok, err := k.token(ctx, k.tokenURL(), url.Values{"grant_type": {"client_credentials"}})
	if err != nil {
		return "", fmt.Errorf("service account token: %w", err)
	}
	k.adminToken = tok.AccessToken
	// Renew well before expiry so a request never carries a dying token.
	k.adminUntil = time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second / 2)
	return k.adminToken, nil
}

// adminRequest calls the Admin API, retrying once with a new service-account
// token if the cached one is refused (Keycloak restarted, keys rotated...).
func (k *keycloak) adminRequest(ctx context.Context, method, path string, payload interface{}) (int, string, error) {
	status, body, err := k.adminRequestOnce(ctx, method, path, payload)
	if err == nil && status == http.StatusUnauthorized {
		k.mu.Lock()
		k.adminToken = ""
		k.mu.Unlock()
		return k.adminRequestOnce(ctx, method, path, payload)
	}
	return status, body, err
}

func (k *keycloak) adminRequestOnce(ctx context.Context, method, path string, payload interface{}) (int, string, error) {
	token, err := k.admin(ctx)
	if err != nil {
		return 0, "", err
	}

	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return 0, "", err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, k.adminURL(path), body)
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return k.do(req)
}

// userIDByEmail finds the single enabled user whose email is exactly email.
func (k *keycloak) userIDByEmail(ctx context.Context, email string) (string, error) {
	q := url.Values{"email": {email}, "exact": {"true"}, "briefRepresentation": {"true"}}
	status, body, err := k.adminRequest(ctx, http.MethodGet, "/users?"+q.Encode(), nil)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("user search: HTTP %d", status)
	}

	var users []struct {
		ID      string `json:"id"`
		Email   string `json:"email"`
		Enabled bool   `json:"enabled"`
	}
	if err := json.Unmarshal([]byte(body), &users); err != nil {
		return "", fmt.Errorf("user search: %w", err)
	}

	var id string
	for _, u := range users {
		if !u.Enabled || !strings.EqualFold(u.Email, email) {
			continue
		}
		if id != "" {
			return "", fmt.Errorf("more than one user with email %s", email)
		}
		id = u.ID
	}
	if id == "" {
		return "", errUnknownUser
	}
	return id, nil
}

// link makes the user resolvable by the JWT authorization grant: Keycloak only
// accepts an assertion whose sub is the user's identity at the IdP. We use the
// Keycloak user id as that identity. 409 means the link already exists.
func (k *keycloak) link(ctx context.Context, userID, email string) error {
	payload := map[string]string{
		"identityProvider": k.clientID,
		"userId":           userID,
		"userName":         email,
	}
	path := "/users/" + url.PathEscape(userID) + "/federated-identity/" + url.PathEscape(k.clientID)
	status, _, err := k.adminRequest(ctx, http.MethodPost, path, payload)
	if err != nil {
		return err
	}
	if status != http.StatusNoContent && status != http.StatusCreated && status != http.StatusConflict {
		return fmt.Errorf("link user to identity provider: HTTP %d", status)
	}
	return nil
}

func (k *keycloak) do(req *http.Request) (int, string, error) {
	resp, err := k.http.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return 0, "", err
	}
	return resp.StatusCode, string(body), nil
}
