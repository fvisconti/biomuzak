package tidal

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestInitiateDeviceAuthSendsBasicAuth: Tidal's device_authorization endpoint
// rejects anonymous requests (401 www-authenticate: Basic); the flow must
// authenticate with client_id:client_secret.
func TestInitiateDeviceAuthSendsBasicAuth(t *testing.T) {
	var authHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader = r.Header.Get("Authorization")
		require.NoError(t, r.ParseForm())
		assert.Equal(t, "cid", r.PostForm.Get("client_id"))
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"deviceCode":"dc","userCode":"UC","verificationUri":"https://v",` +
			`"verificationUriComplete":"https://vc","expiresIn":300,"interval":0}`))
	}))
	defer srv.Close()

	a := &AuthClient{ClientID: "cid", ClientSecret: "csec", BaseURL: srv.URL, HTTPClient: srv.Client()}
	req, err := a.InitiateDeviceAuth(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "dc", req.DeviceCode)
	assert.Equal(t, "UC", req.UserCode)
	assert.Equal(t, "https://vc", req.VerificationUriComplete)

	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("cid:csec"))
	assert.Equal(t, want, authHeader)
}

// TestInitiateDeviceAuthSurfacesError: a 401/400 body must fail loudly
// instead of decoding into an empty request.
func TestInitiateDeviceAuthSurfacesError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":"invalid_client"}`))
	}))
	defer srv.Close()

	a := &AuthClient{ClientID: "cid", ClientSecret: "csec", BaseURL: srv.URL, HTTPClient: srv.Client()}
	_, err := a.InitiateDeviceAuth(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "401")
}

// TestWaitForDeviceAuthPollsUntilApproved: authorization_pending responses
// are retried until the token endpoint succeeds.
func TestWaitForDeviceAuthPollsUntilApproved(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) < 3 {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"error":"authorization_pending"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"access_token":"acc","refresh_token":"ref","expires_in":3600}`))
	}))
	defer srv.Close()

	a := &AuthClient{ClientID: "cid", ClientSecret: "csec", BaseURL: srv.URL, HTTPClient: srv.Client()}
	tr, err := a.WaitForDeviceAuth(context.Background(), "dc", 0)
	require.NoError(t, err)
	assert.Equal(t, "acc", tr.AccessToken)
	assert.GreaterOrEqual(t, calls.Load(), int32(3))
}
