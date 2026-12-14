// Tests for the public configuration endpoint.
//
// Objective: GET /api/config reports whether Tidal credentials are present,
// so the UI can disable the pairing button before the backend answers 503.
//
// Given/When/Then: given a config with (or without) Tidal credentials, when
// PublicConfig is called, then tidal_configured mirrors credential presence.
//
// Edge cases: id without secret, secret without id, empty config.
package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"

	"go-postgres-example/pkg/config"
)

func TestPublicConfigTidalConfigured(t *testing.T) {
	tests := []struct {
		name string
		id   string
		sec  string
		want bool
	}{
		{name: "both credentials set", id: "id", sec: "secret", want: true},
		{name: "id without secret", id: "id", sec: "", want: false},
		{name: "secret without id", id: "", sec: "secret", want: false},
		{name: "neither set", id: "", sec: "", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer db.Close()
			_ = mock

			h := NewAuthHandler(db, &config.Config{
				TidalClientID:     tt.id,
				TidalClientSecret: tt.sec,
			}, nil)

			rr := httptest.NewRecorder()
			h.PublicConfig(rr, httptest.NewRequest(http.MethodGet, "/api/config", nil))
			require.Equal(t, http.StatusOK, rr.Code)

			var body map[string]any
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))

			got, ok := body["tidal_configured"].(bool)
			require.True(t, ok, "tidal_configured missing from response")
			require.Equal(t, tt.want, got)
		})
	}
}
