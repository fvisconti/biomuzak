package handlers

import (
	"log"

	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"time"

	"go-postgres-example/pkg/middleware"

	"go-postgres-example/pkg/tidal"
)

// devicePair is one in-flight device-authorization attempt.
type devicePair struct {
	userID    int
	userCode  string
	req       *tidal.DeviceAuthRequest
	status    string // pending | authorized | failed
	errMsg    string
	username  string
	expiresAt time.Time
}

// devicePairTTL bounds how long a pair result is retained for polling.
const devicePairTTL = 15 * time.Minute

func (h *TidalHandler) devicePairStore() map[string]*devicePair {
	h.devicePairMu.Lock()
	defer h.devicePairMu.Unlock()
	if h.pendingDevice == nil {
		h.pendingDevice = make(map[string]*devicePair)
	}
	return h.pendingDevice
}

// DevicePairStartHandler initiates a Tidal device authorization (go-tiddl)
// and waits for approval in the background; the status endpoint reports the
// outcome. Used when TIDAL_AUTH_FLOW=device.
func (h *TidalHandler) DevicePairStartHandler(w http.ResponseWriter, r *http.Request) {
	if h.pairingDisabled(w) {
		return
	}
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Unauthorized"})
		return
	}
	id, secret := h.Cfg.TidalDeviceClientID, h.Cfg.TidalDeviceClientSecret
	if id == "" {
		id, secret = h.Cfg.TidalClientID, h.Cfg.TidalClientSecret
	}

	initiate := h.initiateDeviceAuth
	if initiate == nil {
		initiate = func(ctx context.Context, clientID, clientSecret string) (*tidal.DeviceAuthRequest, error) {
			return tidal.NewAuthClient(clientID, clientSecret, nil).InitiateDeviceAuth(ctx)
		}
	}
	req, err := initiate(r.Context(), id, secret)
	if err != nil {
		log.Printf("tidal device auth initiation failed: %v", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "Tidal device auth initiation failed"})
		return
	}

	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "state generation failed"})
		return
	}
	pairID := hex.EncodeToString(buf)

	store := h.devicePairStore()
	h.devicePairMu.Lock()
	for k, v := range store {
		if time.Now().After(v.expiresAt.Add(devicePairTTL)) {
			delete(store, k)
		}
	}
	store[pairID] = &devicePair{
		userID:    userID,
		userCode:  req.UserCode,
		req:       req,
		status:    "pending",
		expiresAt: time.Now().Add(devicePairTTL),
	}
	h.devicePairMu.Unlock()

	wait := h.waitForDeviceAuth
	if wait == nil {
		wait = func(ctx context.Context, clientID, clientSecret string, authReq *tidal.DeviceAuthRequest) (*tidal.TokenResponse, error) {
			return tidal.NewAuthClient(clientID, clientSecret, nil).
				WaitForDeviceAuth(ctx, authReq.DeviceCode, authReq.Interval)
		}
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(),
			time.Duration(req.ExpiresIn)*time.Second)
		defer cancel()
		tr, err := wait(ctx, id, secret, req)
		h.devicePairMu.Lock()
		pair, ok := store[pairID]
		if ok && pair.status == "pending" {
			if err != nil {
				pair.status = "failed"
				pair.errMsg = "device authorization failed or expired"
			} else {
				pair.status = "authorized"
				pair.username = tr.User.Username
				creds := &tidal.Credentials{
					UserID:               pair.userID,
					TidalUserID:          tr.User.UserID,
					TidalUsername:        tr.User.Username,
					AccessToken:          tr.AccessToken,
					RefreshToken:         tr.RefreshToken,
					AccessTokenExpiresAt: time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second),
				}
				if err := tidal.UpsertCredentials(context.Background(), h.DB, creds); err != nil {
					pair.status = "failed"
					pair.errMsg = "failed to store credentials"
				}
			}
		}
		h.devicePairMu.Unlock()
	}()

	verification := req.VerificationUriComplete
	if verification == "" {
		verification = req.VerificationUri
	}
	writeJSON(w, http.StatusAccepted, map[string]string{
		"pairId":          pairID,
		"userCode":        req.UserCode,
		"verificationUri": verification,
	})
}

// devicePairSnapshot is an immutable copy of a pair's observable state,
// taken under the store mutex so pollers never race the background worker.
type devicePairSnapshot struct {
	status    string
	username  string
	errMsg    string
	expiresAt time.Time
}

// snapshotDevicePair returns the visible state of a pair under the mutex.
func (h *TidalHandler) snapshotDevicePair(pairID string) (devicePairSnapshot, bool) {
	h.devicePairMu.Lock()
	defer h.devicePairMu.Unlock()
	pair, ok := h.pendingDevice[pairID]
	if !ok {
		return devicePairSnapshot{}, false
	}
	return devicePairSnapshot{
		status:    pair.status,
		username:  pair.username,
		errMsg:    pair.errMsg,
		expiresAt: pair.expiresAt,
	}, true
}

// DevicePairStatusHandler reports the outcome of a device authorization.
func (h *TidalHandler) DevicePairStatusHandler(w http.ResponseWriter, r *http.Request) {
	pairID := r.URL.Query().Get("pairId")
	pair, ok := h.snapshotDevicePair(pairID)
	if !ok || time.Now().After(pair.expiresAt) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Unknown pair"})
		return
	}
	body := map[string]string{"status": pair.status}
	if pair.username != "" {
		body["tidalUsername"] = pair.username
	}
	if pair.errMsg != "" {
		body["error"] = pair.errMsg
	}
	writeJSON(w, http.StatusOK, body)
}
