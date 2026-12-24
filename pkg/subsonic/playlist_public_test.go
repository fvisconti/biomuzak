package subsonic

import (
	"context"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"go-postgres-example/pkg/config"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGetPlaylistsListsAllUsers: Subsonic clients discover every household
// collection, not just the caller's own.
func TestGetPlaylistsListsAllUsers(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	mock.ExpectQuery(regexp.QuoteMeta("LEFT JOIN users u")).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "user_id", "name", "created_at", "updated_at", "sort_key", "song_count", "owner_name",
		}).
			AddRow(1, 1, "Mine", time.Now(), time.Now(), "", 2, "alice").
			AddRow(2, 2, "Theirs", time.Now(), time.Now(), "", 5, "bob"))

	h := NewHandler(db, &config.Config{}, nil)
	req := httptest.NewRequest("GET", "/getPlaylists?f=json", nil)
	req = req.WithContext(context.WithValue(req.Context(), userIDKey, 1))
	rr := httptest.NewRecorder()
	h.GetPlaylists(rr, req)

	require.Equal(t, 200, rr.Code)
	assert.Contains(t, rr.Body.String(), "Mine")
	assert.Contains(t, rr.Body.String(), "Theirs")
	assert.NoError(t, mock.ExpectationsWereMet())
}
