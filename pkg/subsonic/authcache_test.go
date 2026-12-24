package subsonic

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"go-postgres-example/pkg/auth"
	"go-postgres-example/pkg/config"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAuthVerdictCache_HitMissExpiryAndCap(t *testing.T) {
	c := newAuthVerdictCache(50 * time.Millisecond)

	key := c.key("admin", "pw")
	assert.False(t, c.allowed(key), "miss before grant")
	c.grant(key)
	assert.True(t, c.allowed(key), "hit after grant")

	// A different password for the same user must not reuse the verdict.
	assert.False(t, c.allowed(c.key("admin", "other")))

	time.Sleep(80 * time.Millisecond)
	assert.False(t, c.allowed(key), "verdict expires after TTL")

	c.maxKeys = 1
	for i := 0; i < 3; i++ {
		c.grant(c.key("u", string(rune('a'+i))))
	}
	c.mu.Lock()
	n := len(c.entries)
	c.mu.Unlock()
	assert.LessOrEqual(t, n, 1, "cache stays bounded")
}

// TestAuthMiddleware_ReusesVerifiedPassword: a legacy-mode client sends the
// password on every request; verifying it with bcrypt (cost 14 ≈ 1 s on this
// host) per request is what made syncing take hours. The second identical
// request must be served from the verdict cache instead.
func TestAuthMiddleware_ReusesVerifiedPassword(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create mock: %v", err)
	}
	defer db.Close()

	hash, err := auth.HashPassword("s3cret")
	require.NoError(t, err)

	mock.ExpectQuery("SELECT id, password_hash FROM users").
		WillReturnRows(sqlmock.NewRows([]string{"id", "password_hash"}).AddRow(7, hash))
	mock.ExpectQuery("SELECT id, password_hash FROM users").
		WillReturnRows(sqlmock.NewRows([]string{"id", "password_hash"}).AddRow(7, hash))

	mw := AuthMiddleware(db, &config.Config{JWTSecret: "test-secret", SubsonicAuthCacheTTL: 300})

	do := func(pw string) time.Duration {
		q := url.Values{}
		q.Set("u", "admin")
		q.Set("p", pw)
		req := httptest.NewRequest("GET", "/rest/ping?"+q.Encode(), nil)
		start := time.Now()
		mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		})).ServeHTTP(httptest.NewRecorder(), req)
		return time.Since(start)
	}

	first := do("s3cret")
	second := do("s3cret")
	assert.Less(t, second.Milliseconds(), int64(250),
		"cached verdict must skip bcrypt (first took %v)", first)
	assert.Greater(t, first, second, "first request pays the bcrypt cost")

	// A wrong password is never served from the cache.
	mock.ExpectQuery("SELECT id, password_hash FROM users").
		WillReturnRows(sqlmock.NewRows([]string{"id", "password_hash"}).AddRow(7, hash))
	q := url.Values{}
	q.Set("u", "admin")
	q.Set("p", "wrong")
	req := httptest.NewRequest("GET", "/rest/ping?"+q.Encode(), nil)
	rr := httptest.NewRecorder()
	mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})).ServeHTTP(rr, req)
	// middleware rejects before next: status stays 200 from handler but body carries the failure
	assert.Contains(t, rr.Body.String(), "failed")
}
