package subsonic

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"go-postgres-example/pkg/config"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGetAlbumList2_RespectsSizeAndOffset: the Subsonic contract caps the
// list with size/offset; ignoring them sent clients the whole catalog
// (2,018 albums / 589 KB for size=20).
func TestGetAlbumList2_RespectsSizeAndOffset(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	mock.ExpectQuery(`LIMIT \$1 OFFSET \$2`).
		WithArgs(20, 40).
		WillReturnRows(sqlmock.NewRows([]string{"artist", "album"}).
			AddRow("A", "One").AddRow("B", "Two"))

	h := NewHandler(db, &config.Config{JWTSecret: "test-secret"}, nil)
	req := httptest.NewRequest("GET", "/getAlbumList2.view?f=json&size=20&offset=40&type=frequent", nil)
	req = req.WithContext(context.WithValue(req.Context(), userIDKey, 7))
	rr := httptest.NewRecorder()
	h.GetAlbums(rr, req)

	require.Equal(t, 200, rr.Code)
	var body map[string]interface{}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	resp := body["subsonic-response"].(map[string]interface{})
	list := resp["albumList2"].(map[string]interface{})
	albums := list["album"].([]interface{})
	assert.Len(t, albums, 2)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestGetAlbumList2_ByYearFilters: type=byYear must restrict to the year
// window instead of returning the whole catalog.
func TestGetAlbumList2_ByYearFilters(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	mock.ExpectQuery(`year BETWEEN \$1 AND \$2`).
		WithArgs(2020, 2021, 20, 40).
		WillReturnRows(sqlmock.NewRows([]string{"artist", "album"}).AddRow("A", "One"))

	h := NewHandler(db, &config.Config{JWTSecret: "test-secret"}, nil)
	req := httptest.NewRequest("GET", "/getAlbumList2.view?f=json&size=20&offset=40&type=byYear&fromYear=2020&toYear=2021", nil)
	req = req.WithContext(context.WithValue(req.Context(), userIDKey, 7))
	rr := httptest.NewRecorder()
	h.GetAlbums(rr, req)

	require.Equal(t, 200, rr.Code)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestGetArtistWithoutIDReturnsIndex: getArtist with no id is the artist
// index; answering "Artist not found" leaves clients with an empty Artists
// tab and no contract to parse.
func TestGetArtistWithoutIDReturnsIndex(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	mock.ExpectQuery(`GROUP BY artist`).
		WillReturnRows(sqlmock.NewRows([]string{"artist", "songs_count", "album_count"}).
			AddRow("Ada", 5, 2).AddRow("Bo", 1, 1))

	h := NewHandler(db, &config.Config{JWTSecret: "test-secret"}, nil)
	req := httptest.NewRequest("GET", "/getArtist.view?f=json", nil)
	req = req.WithContext(context.WithValue(req.Context(), userIDKey, 7))
	rr := httptest.NewRecorder()
	h.GetArtist(rr, req)

	require.Equal(t, 200, rr.Code)
	var body map[string]interface{}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	resp := body["subsonic-response"].(map[string]interface{})
	artists := resp["artists"].(map[string]interface{})["artist"].([]interface{})
	assert.Len(t, artists, 2)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestGetRandomSongsCarriesCoverArtAndFormat: the shared browse query must
// carry fingerprint_hash/file_path, else toSong omits coverArt/suffix/
// contentType and clients get half-empty song objects on home screens and
// album track lists (the single-song getSong path was fixed earlier via a
// different query and masked this one).
func TestGetRandomSongsCarriesCoverArtAndFormat(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	mock.ExpectQuery(`fingerprint_hash, s\.file_path`).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "title", "artist", "album", "year", "genre",
			"duration", "bitrate", "file_size", "last_modified",
			"fingerprint_hash", "file_path",
		}).AddRow(1, "T", "A", "Al", 2020, "Rock", 100, 128, 1000,
			time.Now(), "fphash", "songs/a.flac"))

	h := NewHandler(db, &config.Config{JWTSecret: "test-secret"}, nil)
	req := httptest.NewRequest("GET", "/getRandomSongs.view?f=json&size=5", nil)
	req = req.WithContext(context.WithValue(req.Context(), userIDKey, 7))
	rr := httptest.NewRecorder()
	h.GetRandomSongs(rr, req)

	require.Equal(t, 200, rr.Code)
	assert.Contains(t, rr.Body.String(), `"coverArt":"fphash"`)
	assert.Contains(t, rr.Body.String(), `"suffix":"flac"`)
	assert.Contains(t, rr.Body.String(), `"contentType":"audio/flac"`)
	assert.NoError(t, mock.ExpectationsWereMet())
}
