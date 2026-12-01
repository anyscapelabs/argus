package Chat

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/anyscapelabs/argus/Keyring"
	"github.com/anyscapelabs/argus/Services/Shared"
)

// The router chooses the live model. Webviews cannot set Authorization on the
// WebSocket upgrade, so a session signs a request for a single-use voice ticket.
func (s *Service) LiveConfig(agentID string) Shared.LiveConfigResult {
	if aerr := s.Core.Ready(); aerr != nil {
		return Shared.LiveConfigResult{Error: aerr}
	}
	agentID = normalizeAgentID(agentID)
	base := s.routerBaseURL()
	if base == "" {
		return Shared.LiveConfigResult{Error: Shared.NewError(Shared.CodeNotConfigured, "The router is not configured")}
	}
	cred, err := Keyring.GetRouterCredential()
	if err != nil || cred.Token == "" {
		return Shared.LiveConfigResult{Error: Shared.NewError(Shared.CodeNotConfigured, "Connect your account before a voice call")}
	}
	wsURL, err := liveCredentialURL(base, cred)
	if err != nil {
		return Shared.LiveConfigResult{Error: Shared.NewError(Shared.CodeProviderError, err.Error())}
	}
	if wsURL == "" {
		return Shared.LiveConfigResult{Error: Shared.NewError(Shared.CodeBadInput, "The router URL is not valid")}
	}
	profile, err := s.ensureAgent(agentID)
	if err != nil {
		return Shared.LiveConfigResult{Error: Shared.NewError(Shared.CodeStorage, err.Error())}
	}
	sessionID := s.beginLiveToolSession(agentID, agentName(profile))
	return Shared.LiveConfigResult{Config: &Shared.LiveConfig{
		WsURL:             wsURL,
		SessionID:         sessionID,
		SystemInstruction: s.liveSystemPrompt(profile),
		Tools:             liveFunctionDeclarations(),
	}}
}

func (s *Service) routerBaseURL() string {
	if s.Core == nil || s.Core.Store == nil {
		return ""
	}
	provider, ok := s.Core.Store.Get().Provider(Shared.RouterProviderID)
	if !ok {
		return ""
	}
	base := provider.BaseURL
	if ov := s.baseURLOverride(Shared.RouterProviderID); ov != "" {
		base = ov
	}
	return strings.TrimRight(base, "/")
}

func liveWSURL(base, key string) string {
	return liveURL(base, "key", key)
}

func liveCredentialURL(base string, cred Keyring.RouterCredential) (string, error) {
	if cred.ServerURL == "" {
		return liveWSURL(base, cred.Token), nil
	}
	if base != cred.ServerURL+"/v1" {
		return "", errors.New("the voice gateway does not match your session")
	}
	req, err := http.NewRequest(http.MethodPost, base+"/live/ticket", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+cred.Token)
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return "", errors.New("could not reach the voice gateway")
	}
	defer res.Body.Close()
	var result struct {
		Ticket string `json:"ticket"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&result) != nil || result.Ticket == "" {
		return "", errors.New("could not authorize this voice call")
	}
	return liveURL(base, "ticket", result.Ticket), nil
}

func liveURL(base, parameter, key string) string {
	u, err := url.Parse(base)
	if err != nil {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		u.Scheme = "wss"
	default:
		u.Scheme = "ws"
	}
	u.Path = strings.TrimSuffix(u.Path, "/") + "/live"
	q := u.Query()
	q.Set(parameter, key)
	u.RawQuery = q.Encode()
	return u.String()
}
