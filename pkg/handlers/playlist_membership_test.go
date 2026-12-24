package handlers_test

// Tests for POST /api/playlists/membership: given a selection of song ids,
// report which of the caller's own playlists already contain them, so the
// Add-to-playlist dialog can flag "already in playlist" before adding.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"go-postgres-example/pkg/config"
	"go-postgres-example/pkg/handlers"
	"go-postgres-example/pkg/middleware"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const membershipQuery = "SELECT ps.playlist_id, ps.song_id FROM playlist_songs ps JOIN playlists p ON p.id = ps.playlist_id WHERE p.user_id = $1 AND ps.song_id IN ($2, $3) ORDER BY ps.playlist_id, ps.song_id"

func TestPlaylistMembership_OK(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	mock.ExpectQuery(regexp.QuoteMeta(membershipQuery)).
		WithArgs(1, 5, 6).
		WillReturnRows(sqlmock.NewRows([]string{"playlist_id", "song_id"}).
			AddRow(3, 5).AddRow(3, 6).AddRow(4, 5))

	h := handlers.NewPlaylistHandler(db, &config.Config{JWTSecret: "default-secret"}, nil)
	req := playlistDetailRequest(t, "POST", "/api/playlists/membership", `{"song_ids":[5,6]}`)
	rr := httptest.NewRecorder()

	middleware.Authenticator("default-secret")(
		http.HandlerFunc(h.PlaylistMembershipHandler)).ServeHTTP(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)
	var body struct {
		Memberships map[string][]int `json:"memberships"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	assert.Equal(t, []int{5, 6}, body.Memberships["3"])
	assert.Equal(t, []int{5}, body.Memberships["4"])
	assert.Len(t, body.Memberships, 2)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestPlaylistMembership_EmptySelection: nothing selected is a 400 before
// any database access.
func TestPlaylistMembership_EmptySelection(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	h := handlers.NewPlaylistHandler(db, &config.Config{JWTSecret: "default-secret"}, nil)
	req := playlistDetailRequest(t, "POST", "/api/playlists/membership", `{"song_ids":[]}`)
	rr := httptest.NewRecorder()

	middleware.Authenticator("default-secret")(
		http.HandlerFunc(h.PlaylistMembershipHandler)).ServeHTTP(rr, req)

	assert.Equal(t, http.StatusBadRequest, rr.Code)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestPlaylistMembership_InvalidSongID: a non-positive id is rejected
// before any database access.
func TestPlaylistMembership_InvalidSongID(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	h := handlers.NewPlaylistHandler(db, &config.Config{JWTSecret: "default-secret"}, nil)
	req := playlistDetailRequest(t, "POST", "/api/playlists/membership", `{"song_ids":[0]}`)
	rr := httptest.NewRecorder()

	middleware.Authenticator("default-secret")(
		http.HandlerFunc(h.PlaylistMembershipHandler)).ServeHTTP(rr, req)

	assert.Equal(t, http.StatusBadRequest, rr.Code)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestPlaylistMembership_DedupesSelection: repeated ids are collapsed before
// the query and in the response.
func TestPlaylistMembership_DedupesSelection(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	mock.ExpectQuery(regexp.QuoteMeta(membershipQuery)).
		WithArgs(1, 5, 6).
		WillReturnRows(sqlmock.NewRows([]string{"playlist_id", "song_id"}).AddRow(3, 5))

	h := handlers.NewPlaylistHandler(db, &config.Config{JWTSecret: "default-secret"}, nil)
	req := playlistDetailRequest(t, "POST", "/api/playlists/membership", `{"song_ids":[5,5,6]}`)
	rr := httptest.NewRecorder()

	middleware.Authenticator("default-secret")(
		http.HandlerFunc(h.PlaylistMembershipHandler)).ServeHTTP(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)
	var body struct {
		Memberships map[string][]int `json:"memberships"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	assert.Equal(t, []int{5}, body.Memberships["3"])
	assert.NoError(t, mock.ExpectationsWereMet())
}
