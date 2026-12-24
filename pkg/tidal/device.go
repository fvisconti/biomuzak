package tidal

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DeviceAuthRequest is the device_authorization response: the user code and
// approval link shown to the user, plus the polling parameters.
type DeviceAuthRequest struct {
	DeviceCode              string `json:"deviceCode"`
	UserCode                string `json:"userCode"`
	VerificationUri         string `json:"verificationUri"`
	VerificationUriComplete string `json:"verificationUriComplete"`
	ExpiresIn               int    `json:"expiresIn"`
	Interval                int    `json:"interval"`
}

// InitiateDeviceAuth starts a Tidal device-authorization request. Tidal's
// endpoint demands HTTP Basic authentication (client_id:client_secret);
// requests without it are rejected with 401 www-authenticate: Basic.
func (a *AuthClient) InitiateDeviceAuth(ctx context.Context) (*DeviceAuthRequest, error) {
	form := url.Values{}
	form.Set("client_id", a.ClientID)
	form.Set("scope", tidalScope)
	return a.postDeviceForm(ctx, a.BaseURL+"/device_authorization", form)
}

func (a *AuthClient) postDeviceForm(ctx context.Context, endpoint string, form url.Values) (*DeviceAuthRequest, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("failed to build device auth request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if a.ClientID != "" && a.ClientSecret != "" {
		req.SetBasicAuth(a.ClientID, a.ClientSecret)
	}
	resp, err := a.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("device auth request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read device auth response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("device auth endpoint returned %d: %s", resp.StatusCode, string(body))
	}
	var dr DeviceAuthRequest
	if err := json.Unmarshal(body, &dr); err != nil {
		return nil, fmt.Errorf("failed to parse device auth response: %w", err)
	}
	return &dr, nil
}

// WaitForDeviceAuth polls the token endpoint with the device_code grant until
// the user approves, the code expires, or access is denied.
func (a *AuthClient) WaitForDeviceAuth(ctx context.Context, deviceCode string, initialInterval int) (*TokenResponse, error) {
	interval := initialInterval
	if interval < 0 {
		interval = 5
	}
	for {
		form := url.Values{}
		form.Set("grant_type", "urn:ietf:params:oauth:grant-type:device_code")
		form.Set("device_code", deviceCode)
		form.Set("client_id", a.ClientID)
		form.Set("scope", tidalScope)
		req, err := http.NewRequestWithContext(ctx, "POST", a.BaseURL+"/token", strings.NewReader(form.Encode()))
		if err != nil {
			return nil, fmt.Errorf("failed to build poll request: %w", err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if a.ClientID != "" && a.ClientSecret != "" {
			req.SetBasicAuth(a.ClientID, a.ClientSecret)
		}
		resp, err := a.HTTPClient.Do(req)
		if err != nil {
			return nil, fmt.Errorf("device poll request failed: %w", err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("failed to read poll response: %w", err)
		}
		if resp.StatusCode == http.StatusOK {
			var tr TokenResponse
			if err := json.Unmarshal(body, &tr); err != nil {
				return nil, fmt.Errorf("failed to parse token response: %w", err)
			}
			return &tr, nil
		}
		var errResp struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &errResp)
		switch errResp.Error {
		case "authorization_pending":
			// keep polling
		case "slow_down":
			interval += 5
		case "expired_token", "access_denied":
			return nil, fmt.Errorf("device authorization %s: %s", errResp.Error, string(body))
		default:
			return nil, fmt.Errorf("device poll failed (%d): %s", resp.StatusCode, string(body))
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(interval) * time.Second):
		}
	}
}
