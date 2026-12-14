package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"go-postgres-example/pkg/auth"
	"go-postgres-example/pkg/config"
	"go-postgres-example/pkg/middleware"
	"go-postgres-example/pkg/tidal"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDevicePairFlowStoresCredentials: start hands out the user code, the
// background wait stores the resulting tokens, status reports the username.
func TestDevicePairFlowStoresCredentials(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()
	mock.ExpectExec(`INSERT INTO tidal_credentials`).
		WillReturnResult(sqlmock.NewResult(1, 1))

	h := NewTidalHandler(db, &config.Config{JWTSecret: "default-secret", TidalPairingEnabled: true}, nil)
	h.initiateDeviceAuth = func(context.Context, string, string) (*tidal.DeviceAuthRequest, error) {
		return &tidal.DeviceAuthRequest{
			DeviceCode:              "dc",
			UserCode:                "ABCD-1234",
			VerificationUri:         "https://link.tidal.com",
			VerificationUriComplete: "https://link.tidal.com/approve/ABCD",
			ExpiresIn:               60,
			Interval:                0,
		}, nil
	}
	h.waitForDeviceAuth = func(context.Context, string, string, *tidal.DeviceAuthRequest) (*tidal.TokenResponse, error) {
		tr := &tidal.TokenResponse{AccessToken: "acc", RefreshToken: "ref", ExpiresIn: 3600}
		tr.User.UserID = 42
		tr.User.Username = "me"
		return tr, nil
	}

	token, _ := auth.GenerateJWT(7, "default-secret")
	req := httptest.NewRequest("POST", "/api/tidal/pair/start", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()
	middleware.Authenticator("default-secret")(http.HandlerFunc(h.DevicePairStartHandler)).ServeHTTP(rr, req)

	require.Equal(t, http.StatusAccepted, rr.Code)
	var start map[string]string
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &start))
	assert.Equal(t, "ABCD-1234", start["userCode"])
	assert.NotEmpty(t, start["pairId"])
	assert.Equal(t, "https://link.tidal.com/approve/ABCD", start["verificationUri"])

	var status map[string]string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		req, _ = http.NewRequest("GET", "/api/tidal/pair/status?pairId="+start["pairId"], nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rr = httptest.NewRecorder()
		middleware.Authenticator("default-secret")(http.HandlerFunc(h.DevicePairStatusHandler)).ServeHTTP(rr, req)
		require.Equal(t, http.StatusOK, rr.Code)
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &status))
		if status["status"] != "pending" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	assert.Equal(t, "authorized", status["status"])
	assert.Equal(t, "me", status["tidalUsername"])
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestDevicePairStatusUnknownPair: polling an unknown pair id is a 404.
func TestDevicePairStatusUnknownPair(t *testing.T) {
	db, _, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()
	h := NewTidalHandler(db, &config.Config{JWTSecret: "default-secret", TidalPairingEnabled: true}, nil)

	req := httptest.NewRequest("GET", "/api/tidal/pair/status?pairId=nope", nil)
	rr := httptest.NewRecorder()
	h.DevicePairStatusHandler(rr, req)
	assert.Equal(t, http.StatusNotFound, rr.Code)
}
