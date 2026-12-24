package handlers_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"go-postgres-example/pkg/auth"
	"go-postgres-example/pkg/config"
	"go-postgres-example/pkg/handlers"
	"go-postgres-example/pkg/middleware"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTidalLoginReturnsAuthorizeURL: the authenticated login endpoint hands
// the frontend the Tidal authorize URL and plants the PKCE cookie.
func TestTidalLoginReturnsAuthorizeURL(t *testing.T) {
	db, _, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	cfg := &config.Config{
		JWTSecret:           "default-secret",
		TidalClientID:       "cid",
		TidalRedirectURI:    "https://biomuzak.example/api/tidal/callback",
		TidalPairingEnabled: true,
	}
	h := handlers.NewTidalHandler(db, cfg, nil)

	token, _ := auth.GenerateJWT(7, "default-secret")
	req := httptest.NewRequest("POST", "/api/tidal/login", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()
	middleware.Authenticator("default-secret")(http.HandlerFunc(h.TidalLoginHandler)).ServeHTTP(rr, req)

	require.Equal(t, 200, rr.Code)
	var body map[string]string
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	assert.Contains(t, body["url"], "login.tidal.com/authorize")
	assert.Contains(t, body["url"], "code_challenge_method=S256")
	assert.NotEmpty(t, rr.Result().Header.Get("Set-Cookie"))
}

// TestTidalCallbackHappyPath: with the PKCE cookie planted by the login
// call, the callback exchanges the code, stores credentials and redirects
// back to the frontend.
func TestTidalCallbackHappyPath(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()
	mock.ExpectExec(`INSERT INTO tidal_credentials`).
		WillReturnResult(sqlmock.NewResult(1, 1))

	tokSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"access_token":"acc","refresh_token":"ref","expires_in":3600}`))
	}))
	defer tokSrv.Close()

	cfg := &config.Config{
		JWTSecret:           "default-secret",
		TidalClientID:       "cid",
		TidalRedirectURI:    "https://biomuzak.example/api/tidal/callback",
		TidalPairingEnabled: true,
	}
	h := handlers.NewTidalHandler(db, cfg, nil)
	h.Auth.BaseURL = tokSrv.URL
	h.Auth.HTTPClient = tokSrv.Client()

	token, _ := auth.GenerateJWT(7, "default-secret")
	loginReq := httptest.NewRequest("POST", "/api/tidal/login", nil)
	loginReq.Header.Set("Authorization", "Bearer "+token)
	loginRR := httptest.NewRecorder()
	middleware.Authenticator("default-secret")(http.HandlerFunc(h.TidalLoginHandler)).ServeHTTP(loginRR, loginReq)
	require.Equal(t, 200, loginRR.Code)

	var body map[string]string
	require.NoError(t, json.Unmarshal(loginRR.Body.Bytes(), &body))
	authorizeURL, err := url.Parse(body["url"])
	require.NoError(t, err)
	state := authorizeURL.Query().Get("state")

	cookie := "tidal_pkce=" + state
	cbReq := httptest.NewRequest("GET", "/api/tidal/callback?code=THECODE&state="+state, nil)
	cbReq.Header.Set("Cookie", cookie)
	cbRR := httptest.NewRecorder()
	h.TidalCallbackHandler(cbRR, cbReq)

	assert.Equal(t, http.StatusFound, cbRR.Code)
	assert.True(t, strings.HasPrefix(cbRR.Header().Get("Location"), "/tidal"), "redirect to frontend, got %s", cbRR.Header().Get("Location"))
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestTidalCallbackRejectsUnknownState: a callback without the planted
// cookie (or with a stale state) must not exchange anything.
func TestTidalCallbackRejectsUnknownState(t *testing.T) {
	db, _, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	cfg := &config.Config{JWTSecret: "default-secret", TidalClientID: "cid"}
	h := handlers.NewTidalHandler(db, cfg, nil)

	req := httptest.NewRequest("GET", "/api/tidal/callback?code=X&state=unknown", nil)
	req.Header.Set("Cookie", "tidal_pkce=unknown")
	rr := httptest.NewRecorder()
	h.TidalCallbackHandler(rr, req)

	assert.Equal(t, http.StatusBadRequest, rr.Code)
}

// TestTidalPairingGateDisabled: with pairing disabled the start endpoints
// refuse with 503 instead of pretending to work.
func TestTidalPairingGateDisabled(t *testing.T) {
	db, _, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	cfg := &config.Config{
		JWTSecret:           "default-secret",
		TidalClientID:       "cid",
		TidalClientSecret:   "csec",
		TidalPairingEnabled: false,
	}
	h := handlers.NewTidalHandler(db, cfg, nil)

	token, _ := auth.GenerateJWT(7, "default-secret")
	req := httptest.NewRequest("POST", "/api/tidal/login", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()
	middleware.Authenticator("default-secret")(http.HandlerFunc(h.TidalLoginHandler)).ServeHTTP(rr, req)
	assert.Equal(t, http.StatusServiceUnavailable, rr.Code)

	req = httptest.NewRequest("POST", "/api/tidal/pair/start", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rr = httptest.NewRecorder()
	middleware.Authenticator("default-secret")(http.HandlerFunc(h.DevicePairStartHandler)).ServeHTTP(rr, req)
	assert.Equal(t, http.StatusServiceUnavailable, rr.Code)
}

// TestPublicConfigExposesPairingGate: the frontend greys the button off the
// public config flag.
func TestPublicConfigExposesPairingGate(t *testing.T) {
	db, _, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()
	cfg := &config.Config{JWTSecret: "default-secret", TidalPairingEnabled: true}
	h := handlers.NewAuthHandler(db, cfg, nil)
	rr := httptest.NewRecorder()
	h.PublicConfig(rr, httptest.NewRequest("GET", "/api/config", nil))
	var body map[string]interface{}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	assert.Equal(t, true, body["tidal_pairing_enabled"])
}
