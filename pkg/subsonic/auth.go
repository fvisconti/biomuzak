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

	"go-postgres-example/pkg/auth"
	"go-postgres-example/pkg/config"
)

type contextKey string

const userIDKey contextKey = "userID"

// AuthMiddleware is a middleware that handles Subsonic authentication.
// It supports password auth (p) and token auth (t): the token is derived
// server-side from the username under the JWT secret (see token.go), so it
// can be verified without knowing the plaintext password.
func AuthMiddleware(db *sql.DB, cfg *config.Config) func(http.Handler) http.Handler {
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
						passwordOK = auth.CheckPasswordHash(password, passwordHash)
					}
				} else {
					passwordOK = auth.CheckPasswordHash(password, passwordHash)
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
