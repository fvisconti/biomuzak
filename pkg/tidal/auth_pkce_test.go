package tidal

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGeneratePKCE: the verifier is a high-entropy base64url string and the
// challenge is its unpadded SHA-256, base64url-encoded (S256).
func TestGeneratePKCE(t *testing.T) {
	verifier, challenge, err := GeneratePKCE()
	require.NoError(t, err)

	assert.GreaterOrEqual(t, len(verifier), 43)
	assert.LessOrEqual(t, len(verifier), 128)
	assert.NotContains(t, verifier, "=")
	assert.NotContains(t, verifier, "+")

	sum := sha256.Sum256([]byte(verifier))
	assert.Equal(t, base64.RawURLEncoding.EncodeToString(sum[:]), challenge)
}

// TestBuildAuthorizeURL: the login URL carries the PKCE challenge, the
// redirect URI, the scopes and response_type=code, per the Tidal SDK spec.
func TestBuildAuthorizeURL(t *testing.T) {
	a := &AuthClient{ClientID: "cid"}
	got := a.BuildAuthorizeURL("https://biomuzak.example/api/tidal/callback",
		[]string{"search.read", "collection.read"}, "CHALLENGE", "STATE")

	u, err := url.Parse(got)
	require.NoError(t, err)
	assert.Equal(t, "login.tidal.com", u.Host)
	assert.Equal(t, "/authorize", u.Path)
	q := u.Query()
	assert.Equal(t, "cid", q.Get("client_id"))
	assert.Equal(t, "code", q.Get("response_type"))
	assert.Equal(t, "S256", q.Get("code_challenge_method"))
	assert.Equal(t, "CHALLENGE", q.Get("code_challenge"))
	assert.Equal(t, "https://biomuzak.example/api/tidal/callback", q.Get("redirect_uri"))
	assert.Equal(t, "search.read collection.read", q.Get("scope"))
	assert.Equal(t, "STATE", q.Get("state"))
}

// TestExchangeAuthCode: the code exchange posts the verifier and the redirect
// URI and returns the token pair.
func TestExchangeAuthCode(t *testing.T) {
	var form url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		form = r.PostForm
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"access_token":"acc","refresh_token":"ref","expires_in":3600}`))
	}))
	defer srv.Close()

	a := &AuthClient{ClientID: "cid", ClientSecret: "sec", BaseURL: srv.URL, HTTPClient: srv.Client()}
	tr, err := a.ExchangeAuthCode(context.Background(), "CODE", "VERIFIER", "https://rb")
	require.NoError(t, err)
	assert.Equal(t, "acc", tr.AccessToken)
	assert.Equal(t, "ref", tr.RefreshToken)

	assert.Equal(t, "authorization_code", form.Get("grant_type"))
	assert.Equal(t, "CODE", form.Get("code"))
	assert.Equal(t, "VERIFIER", form.Get("code_verifier"))
	assert.Equal(t, "https://rb", form.Get("redirect_uri"))
	assert.Equal(t, "cid", form.Get("client_id"))
	assert.Equal(t, "sec", form.Get("client_secret"))
}
