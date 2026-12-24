package subsonic

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"go-postgres-example/pkg/auth"
	"go-postgres-example/pkg/config"
)

type contextKey string

const userIDKey contextKey = "userID"

// authVerdictCache remembers that a (username, password) pair recently
// passed bcrypt, so legacy-mode clients that send the password on every
// request do not pay ~1 s of bcrypt CPU per request. Only a SHA-256 of the
// pair is stored, never the password itself; verdicts expire after the TTL,
// which bounds how long a since-changed password would still be accepted.
type authVerdictCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	maxKeys int
	entries map[string]time.Time
}

func newAuthVerdictCache(ttl time.Duration) *authVerdictCache {
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	return &authVerdictCache{ttl: ttl, maxKeys: 1024, entries: map[string]time.Time{}}
}

func (c *authVerdictCache) key(username, password string) string {
	sum := sha256.Sum256([]byte(username + "\x00" + password))
	return hex.EncodeToString(sum[:])
}

func (c *authVerdictCache) allowed(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	exp, ok := c.entries[key]
	if !ok {
		return false
	}
	if time.Now().After(exp) {
		delete(c.entries, key)
		return false
	}
	return true
}

func (c *authVerdictCache) grant(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= c.maxKeys {
		// Bounded by dropping the soonest-to-expire entry.
		var drop string
		var oldest time.Time
		first := true
		for k, e := range c.entries {
			if first || e.Before(oldest) {
				drop, oldest, first = k, e, false
			}
		}
		delete(c.entries, drop)
	}
	c.entries[key] = time.Now().Add(c.ttl)
}

// AuthMiddleware is a middleware that handles Subsonic authentication.
// It supports password auth (p) and token auth (t): the token is derived
// server-side from the username under the JWT secret (see token.go), so it
// can be verified without knowing the plaintext password.
func AuthMiddleware(db *sql.DB, cfg *config.Config) func(http.Handler) http.Handler {
	cache := newAuthVerdictCache(time.Duration(cfg.SubsonicAuthCacheTTL) * time.Second)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			params := r.URL.Query()
			username := params.Get("u")
			password := params.Get("p")
			token := params.Get("t")

			if username == "" {
				respond(w, r, &Response{
					Status: "failed",
					Error: &Error{
						Code:    10,
						Message: "Required parameter 'u' is missing",
					},
				})
				return
			}

			var userID int
			var passwordHash string
			err := db.QueryRow("SELECT id, password_hash FROM users WHERE username = $1", username).Scan(&userID, &passwordHash)
			if err != nil {
				if err == sql.ErrNoRows {
					respond(w, r, &Response{
						Status: "failed",
						Error: &Error{
							Code:    40,
							Message: "Wrong username or password",
						},
					})
					return
				}
				http.Error(w, "Failed to query user", http.StatusInternalServerError)
				return
			}

			// Accept either credential kind: some clients send a password,
			// some a token, some (Tempo) send both. A match on either
			// authenticates; the token compare stays constant-time.
			tokenOK := false
			if token != "" {
				expected := DeriveSubsonicToken(cfg.JWTSecret, username)
				tokenOK = subtle.ConstantTimeCompare([]byte(token), []byte(expected)) == 1
			}

			passwordOK := false
			if password != "" {
				if strings.HasPrefix(password, "enc:") {
					hexPassword, err := hex.DecodeString(strings.TrimPrefix(password, "enc:"))
					if err == nil {
						password = string(hexPassword)
					}
				}
				cacheKey := cache.key(username, password)
				if cache.allowed(cacheKey) {
					passwordOK = true
				} else {
					passwordOK = auth.CheckPasswordHash(password, passwordHash)
					if passwordOK {
						cache.grant(cacheKey)
					}
				}
			}

			if token == "" && password == "" {
				respond(w, r, &Response{
					Status: "failed",
					Error: &Error{
						Code:    10,
						Message: "Required authentication parameters are missing",
					},
				})
				return
			}

			if !tokenOK && !passwordOK {
				// Sanitized trace: lengths + SHA-256 prefixes only, never the
				// secret itself, so failures can be correlated with client
				// payloads without leaking credentials to the log.
				log.Printf("subsonic auth failed: user=%s p_present=%t p_len=%d p_fp=%s t_present=%t t_len=%d t_fp=%s",
					username, password != "", len(password), fingerprint(password),
					token != "", len(token), fingerprint(token))
				message := "Wrong username or password"
				if token != "" && password == "" {
					message = "Wrong username or token"
				}
				respond(w, r, &Response{
					Status: "failed",
					Error: &Error{
						Code:    40,
						Message: message,
					},
				})
				return
			}

			ctx := context.WithValue(r.Context(), userIDKey, userID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// fingerprint returns the first 8 hex chars of the SHA-256 of s — a
// correlation id for logs that never contains the secret itself.
func fingerprint(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:8]
}

// GetUserIDFromContext returns the user ID from the request context
func GetUserIDFromContext(ctx context.Context) (int, bool) {
	userID, ok := ctx.Value(userIDKey).(int)
	return userID, ok
}
