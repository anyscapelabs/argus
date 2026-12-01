package Account

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/anyscapelabs/argus/Keyring"
	"github.com/anyscapelabs/argus/Services/Shared"
)

const offlineGrace = 7 * 24 * time.Hour

type Service struct {
	BeforeTenantChange func() func()
	Core               *Shared.Core
	accountMu          sync.Mutex
	flowMu             sync.Mutex
	pending            *deviceFlow
}

func (s *Service) fenceTenant() func() {
	if s.BeforeTenantChange != nil {
		return s.BeforeTenantChange()
	}
	return func() {}
}

func (s *Service) clearSnapshot() error {
	if s.Core == nil || s.Core.DB == nil {
		return nil
	}
	return s.Core.DB.DeleteAccountEntitlements()
}

func storageError(err error) *Shared.ActionError {
	return Shared.NewError(Shared.CodeStorage, err.Error())
}

func (s *Service) SaveKey(key string) Shared.SaveAccountKeyResult {
	key = strings.TrimSpace(key)
	if !strings.HasPrefix(key, "asp_live") {
		return Shared.SaveAccountKeyResult{Error: Shared.NewError(Shared.CodeKeyFormat, "Argus API keys start with 'asp_live'.")}
	}
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	defer s.fenceTenant()()
	if previous, _ := Keyring.GetSecret(Keyring.AccountKeyRef); previous != key {
		if err := s.clearSnapshot(); err != nil {
			return Shared.SaveAccountKeyResult{Error: storageError(err)}
		}
	}
	if err := Keyring.SetSecret(Keyring.AccountKeyRef, key); err != nil {
		return Shared.SaveAccountKeyResult{Error: storageError(err)}
	}
	// New API key takes precedence over any existing session.
	_ = Keyring.DeleteSecret(Keyring.SessionRef)
	return Shared.SaveAccountKeyResult{Ok: true}
}

func (s *Service) GetKeyStatus() Shared.KeyStatusResult {
	_, err := Keyring.GetRouterCredential()
	if err != nil && !errors.Is(err, Keyring.ErrNotFound) {
		return Shared.KeyStatusResult{Error: storageError(err)}
	}
	return Shared.KeyStatusResult{Status: &Shared.KeyStatus{HasKey: err == nil}}
}

func (s *Service) DeleteKey() Shared.SaveAccountKeyResult {
	s.CancelSignIn()
	s.accountMu.Lock()
	session, _ := Keyring.GetSession()
	release := s.fenceTenant()
	err := errors.Join(Keyring.DeleteSecret(Keyring.AccountKeyRef), Keyring.DeleteSecret(Keyring.SessionRef), s.clearSnapshot())
	if s.Core != nil && s.Core.DB != nil {
		err = errors.Join(err, s.Core.DB.RemoveProviderConfig(Shared.RouterProviderID))
	}
	release()
	s.accountMu.Unlock()
	if session.Token != "" {
		revokeSession(session)
	}
	if err != nil {
		return Shared.SaveAccountKeyResult{Error: storageError(err)}
	}
	return Shared.SaveAccountKeyResult{Ok: true}
}

func readEntitlements(ctx context.Context, serverURL string, cred Keyring.RouterCredential) (Shared.EntitlementsView, int) {
	status, body, err := gatewayRequest(ctx, serverURL+"/api/v1/account/entitlements", nil, cred)
	if err != nil {
		return Shared.EntitlementsView{Error: Shared.NewError(Shared.CodeNetwork, "Could not reach the Argus server.")}, status
	}
	if status/100 != 2 {
		var envelope struct {
			Error *Shared.ActionError `json:"error"`
		}
		if json.Unmarshal(body, &envelope) == nil && envelope.Error != nil {
			return Shared.EntitlementsView{Error: envelope.Error}, status
		}
		if status == 401 || status == 403 {
			return Shared.EntitlementsView{Error: Shared.NewError(Shared.CodeInvalidKey, "Sign in again to continue.")}, status
		}
		return Shared.EntitlementsView{Error: Shared.NewError(Shared.CodeBadResponse, fmt.Sprintf("The server responded with status %d", status))}, status
	}
	var account Shared.Entitlements
	if json.Unmarshal(body, &account) != nil || account.User.ID == "" {
		return Shared.EntitlementsView{Error: Shared.NewError(Shared.CodeBadResponse, "The server did not return an account.")}, status
	}
	return Shared.EntitlementsView{Account: &account}, status
}

// A credential change may not unlock cached data until the gateway has identified its tenant.
func (s *Service) activate(serverURL string, view *Shared.Entitlements, change func() error) error {
	if s.Core == nil || s.Core.DB == nil {
		return errors.New("account storage is not ready")
	}
	previous, _, err := s.Core.DB.GetAppSetting(tenantSettingKey)
	if err != nil {
		return err
	}
	if change != nil || previous != view.User.ID {
		defer s.fenceTenant()()
		if err := s.clearSnapshot(); err != nil {
			return err
		}
		if err := s.isolateAccount(previous, view.User.ID); err != nil {
			return err
		}
	}
	if err := s.saveProviderOverride(serverURL); err != nil {
		return err
	}
	if change != nil {
		if err := change(); err != nil {
			return err
		}
	}
	body, err := json.Marshal(view)
	if err != nil {
		return err
	}
	return s.Core.DB.SaveAccountEntitlements(string(body), time.Now().Unix())
}

func (s *Service) cachedAccount() *Shared.Entitlements {
	if s.Core == nil || s.Core.DB == nil {
		return nil
	}
	payload, at, found, err := s.Core.DB.GetAccountEntitlements()
	if err != nil || !found || time.Since(time.Unix(at, 0)) > offlineGrace {
		return nil
	}
	var view Shared.Entitlements
	if json.Unmarshal([]byte(payload), &view) != nil || view.User.ID == "" {
		return nil
	}
	view.Offline = true
	return &view
}

func (s *Service) Entitlements(serverURL string) Shared.EntitlementsView {
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	serverURL = strings.TrimRight(strings.TrimSpace(serverURL), "/")
	cred, err := Keyring.GetRouterCredential()
	if errors.Is(err, Keyring.ErrNotFound) {
		return Shared.EntitlementsView{Error: Shared.NewError(Shared.CodeNotConfigured, "Sign in to Argus to continue.")}
	}
	if err != nil {
		return Shared.EntitlementsView{Error: storageError(err)}
	}
	if !validHTTPURL(serverURL) || (cred.ServerURL != "" && cred.ServerURL != serverURL) {
		return Shared.EntitlementsView{Error: Shared.NewError(Shared.CodeBadInput, "Sign in to the configured Argus gateway.")}
	}
	view, status := readEntitlements(context.Background(), serverURL, cred)
	var change func() error

	if status == http.StatusUnauthorized {
		// Session expired or invalid. Clear snapshot and try API key fallback.
		if err := s.clearSnapshot(); err != nil {
			return Shared.EntitlementsView{Error: storageError(err)}
		}
		if cred.ServerURL != "" {
			key, err := Keyring.GetSecret(Keyring.AccountKeyRef)
			if err == nil {
				// Try API key.
				keyView, keyStatus := readEntitlements(context.Background(), serverURL, Keyring.RouterCredential{Token: key})
				if keyStatus/100 == 2 {
					// API key works.
					if keyView.Account != nil && keyView.Account.User.ID != cred.UserID {
						// Different user: delete session and refuse.
						change = func() error { return Keyring.DeleteSecret(Keyring.SessionRef) }
						_ = change()
						return Shared.EntitlementsView{Error: Shared.NewError(Shared.CodeInvalidKey, "Your session expired. Sign in again.")}
					}
					// Same user: switch to API key, delete session.
					change = func() error { return Keyring.DeleteSecret(Keyring.SessionRef) }
					view = keyView
				} else if keyStatus == http.StatusUnauthorized || keyStatus == http.StatusForbidden {
					// API key also invalid: delete session and return API key error.
					change = func() error { return Keyring.DeleteSecret(Keyring.SessionRef) }
					_ = change()
					return keyView
				} else {
					// Network or other error: cannot verify API key. Delete session and return network error.
					change = func() error { return Keyring.DeleteSecret(Keyring.SessionRef) }
					_ = change()
					return Shared.EntitlementsView{Error: Shared.NewError(Shared.CodeNetwork, "Could not verify your API key.")}
				}
			} else if errors.Is(err, Keyring.ErrNotFound) {
				// No API key: delete session and return session error.
				change = func() error { return Keyring.DeleteSecret(Keyring.SessionRef) }
				_ = change()
				return view
			} else {
				return Shared.EntitlementsView{Error: storageError(err)}
			}
		}
	} else if status == http.StatusForbidden {
		// Session forbidden (e.g., email not verified). Clear snapshot, delete session, return error.
		if err := s.clearSnapshot(); err != nil {
			return Shared.EntitlementsView{Error: storageError(err)}
		}
		change = func() error { return Keyring.DeleteSecret(Keyring.SessionRef) }
		_ = change()
		return view
	} else if view.Error != nil {
		// Session returned an error (not 401/403). Try cached account if same user and same issuer (or legacy key).
		if cached := s.cachedAccount(); cached != nil && (cred.ServerURL == "" || cached.User.ID == cred.UserID) {
			return Shared.EntitlementsView{Account: cached}
		}
	}
	if view.Error == nil {
		if err := s.activate(serverURL, view.Account, change); err != nil {
			return Shared.EntitlementsView{Error: storageError(err)}
		}
	}
	return view
}
