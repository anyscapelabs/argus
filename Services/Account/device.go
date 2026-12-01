package Account

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/anyscapelabs/argus/Keyring"
	"github.com/anyscapelabs/argus/Services/Shared"
)

const desktopClient = "argus-desktop"

var gatewayClient = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func validHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback())
}

func gatewayRequest(ctx context.Context, endpoint string, payload map[string]string, cred Keyring.RouterCredential) (int, []byte, error) {
	method := http.MethodGet
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		method, body = http.MethodPost, bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cred.ServerURL != "" {
		req.Header.Set("Authorization", "Bearer "+cred.Token)
	} else if cred.Token != "" {
		req.Header.Set("x-api-key", cred.Token)
	}
	res, err := gatewayClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	const max = 1 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, max+1))
	if len(data) > max {
		err = errors.New("oversized gateway response")
	}
	return res.StatusCode, data, err
}

func revokeSession(cred Keyring.RouterCredential) {
	status, _, err := gatewayRequest(context.Background(), cred.ServerURL+"/api/v1/auth/sign-out", map[string]string{}, cred)
	if err != nil || status/100 != 2 {
		log.Printf("account: remote session sign-out unavailable (HTTP %d)", status)
	}
}

type deviceFlow struct {
	ctx                   context.Context
	cancel                context.CancelFunc
	serverURL, deviceCode string
	nextPoll, expires     time.Time
	interval              int
	polling               bool
}

func (s *Service) BeginSignIn(serverURL string) (Shared.DesktopSignIn, error) {
	serverURL = strings.TrimRight(strings.TrimSpace(serverURL), "/")
	if !validHTTPURL(serverURL) || strings.Contains(serverURL, "?") {
		return Shared.DesktopSignIn{}, errors.New("invalid Argus gateway address")
	}
	ctx, cancel := context.WithCancel(context.Background())
	f := &deviceFlow{ctx: ctx, cancel: cancel, serverURL: serverURL}
	s.flowMu.Lock()
	if s.pending != nil {
		s.pending.cancel()
	}
	s.pending = f
	s.flowMu.Unlock()
	status, data, err := gatewayRequest(ctx, serverURL+"/api/v1/auth/device/code", map[string]string{"client_id": desktopClient, "scope": "desktop"}, Keyring.RouterCredential{})
	s.flowMu.Lock()
	defer s.flowMu.Unlock()
	if s.pending != f {
		return Shared.DesktopSignIn{}, errors.New("sign-in cancelled")
	}
	failure := func(reason string) (Shared.DesktopSignIn, error) {
		cancel()
		s.pending = nil
		return Shared.DesktopSignIn{}, errors.New(reason)
	}
	if err != nil {
		return failure("Could not reach the Argus gateway. Check your connection and try again.")
	}
	if status == http.StatusNotFound {
		return failure("The Argus gateway does not support desktop sign-in yet. Deploy the latest gateway and try again.")
	}
	if status/100 != 2 {
		var body struct {
			Error            string `json:"error"`
			ErrorDescription string `json:"error_description"`
			Message          string `json:"message"`
		}
		_ = json.Unmarshal(data, &body)
		detail := body.ErrorDescription
		if detail == "" {
			detail = body.Message
		}
		if detail == "" {
			detail = body.Error
		}
		if detail == "" {
			detail = fmt.Sprintf("HTTP %d", status)
		}
		return failure("Could not start desktop sign-in: " + detail)
	}
	var code struct {
		DeviceCode string `json:"device_code"`
		UserCode   string `json:"user_code"`
		URL        string `json:"verification_uri_complete"`
		ExpiresIn  int    `json:"expires_in"`
		Interval   int    `json:"interval"`
	}
	if json.Unmarshal(data, &code) != nil || !validHTTPURL(code.URL) || code.DeviceCode == "" || code.UserCode == "" || code.ExpiresIn < 1 || code.ExpiresIn > 86400 || code.Interval < 1 || code.Interval > code.ExpiresIn {
		return failure("The Argus gateway returned an invalid sign-in response. Update the gateway and try again.")
	}
	f.deviceCode, f.interval = code.DeviceCode, code.Interval+1
	f.expires = time.Now().Add(time.Duration(code.ExpiresIn) * time.Second)
	f.nextPoll = time.Now().Add(time.Duration(f.interval) * time.Second)
	return Shared.DesktopSignIn{VerificationURL: code.URL, UserCode: code.UserCode, Interval: f.interval, ExpiresIn: code.ExpiresIn}, nil
}

func (s *Service) CancelSignIn() {
	s.flowMu.Lock()
	defer s.flowMu.Unlock()
	if s.pending != nil {
		s.pending.cancel()
		s.pending = nil
	}
}

func (s *Service) CheckSignIn() (Shared.SignInPoll, error) {
	authenticated := false
	defer func() {
		if authenticated && s.Core != nil {
			s.Core.EmitEvent(Shared.EventAccountAuthenticated, nil)
		}
	}()
	s.flowMu.Lock()
	f := s.pending
	switch {
	case f == nil:
		s.flowMu.Unlock()
		return Shared.SignInPoll{Status: "idle"}, nil
	case f.polling || f.deviceCode == "":
		s.flowMu.Unlock()
		return Shared.SignInPoll{Status: "pending", Interval: 1}, nil
	case !time.Now().Before(f.expires):
		f.cancel()
		s.pending = nil
		s.flowMu.Unlock()
		return Shared.SignInPoll{Status: "expired"}, nil
	case time.Now().Before(f.nextPoll):
		delay := int(math.Ceil(time.Until(f.nextPoll).Seconds()))
		s.flowMu.Unlock()
		return Shared.SignInPoll{Status: "pending", Interval: max(1, delay)}, nil
	}
	f.polling = true
	s.flowMu.Unlock()
	status, data, err := gatewayRequest(f.ctx, f.serverURL+"/api/v1/auth/device/token", map[string]string{
		"grant_type": "urn:ietf:params:oauth:grant-type:device_code", "client_id": desktopClient, "device_code": f.deviceCode,
	}, Keyring.RouterCredential{})
	var result struct {
		Token string `json:"access_token"`
		Type  string `json:"token_type"`
		Error string `json:"error"`
	}
	decoded := json.Unmarshal(data, &result) == nil
	issued := decoded && status/100 == 2 && strings.EqualFold(result.Type, "Bearer") && result.Token != ""
	credential := Keyring.RouterCredential{Token: result.Token, ServerURL: f.serverURL}
	var proof Shared.EntitlementsView
	if issued {
		proof, _ = readEntitlements(f.ctx, f.serverURL, credential)
	}
	s.flowMu.Lock()
	defer s.flowMu.Unlock()
	f.polling = false
	if s.pending != f {
		if issued {
			go revokeSession(credential)
		}
		return Shared.SignInPoll{Status: "idle"}, nil
	}
	if err != nil || status == 429 || status >= 500 || result.Error == "authorization_pending" || result.Error == "slow_down" {
		if status == 429 || result.Error == "slow_down" {
			f.interval += 5
		}
		f.nextPoll = time.Now().Add(time.Duration(f.interval) * time.Second)
		return Shared.SignInPoll{Status: "pending", Interval: f.interval}, nil
	}
	f.cancel()
	s.pending = nil
	if issued {
		if proof.Error != nil {
			go revokeSession(credential)
			return Shared.SignInPoll{}, proof.Error
		}
		s.accountMu.Lock()
		defer s.accountMu.Unlock()
		credential.UserID = proof.Account.User.ID
		if err := s.activate(f.serverURL, proof.Account, func() error { return Keyring.SaveSession(credential) }); err != nil {
			_ = Keyring.DeleteSecret(Keyring.SessionRef)
			go revokeSession(credential)
			return Shared.SignInPoll{}, err
		}
		authenticated = true
		return Shared.SignInPoll{Status: "approved", Account: proof.Account}, nil
	}
	switch result.Error {
	case "access_denied":
		return Shared.SignInPoll{Status: "denied"}, nil
	case "expired_token", "invalid_grant":
		return Shared.SignInPoll{Status: "expired"}, nil
	}
	return Shared.SignInPoll{}, fmt.Errorf("desktop sign-in was not completed (HTTP %d); start sign-in again", status)
}
