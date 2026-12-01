package Account

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anyscapelabs/argus/Keyring"
	"github.com/anyscapelabs/argus/Services/Shared"
	"github.com/anyscapelabs/argus/Storage"
	"github.com/zalando/go-keyring"
)

func deviceCode(w http.ResponseWriter) {
	fmt.Fprint(w, `{"device_code":"private-device-code","user_code":"ABCDEF23","verification_uri_complete":"https://console.example/auth/desktop?user_code=ABCDEF23","expires_in":600,"interval":5}`)
}

func deviceTokenPending(w http.ResponseWriter) {
	w.WriteHeader(400)
	fmt.Fprint(w, `{"error":"authorization_pending"}`)
}

func TestBeginSignInReportsUnsupportedGateway(t *testing.T) {
	keyring.MockInit()
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	s := Service{}
	_, err := s.BeginSignIn(server.URL)
	if err == nil || !strings.Contains(err.Error(), "does not support desktop sign-in") {
		t.Fatalf("expected unsupported-gateway error, got %v", err)
	}
	if s.pending != nil {
		t.Fatal("failed sign-in left a pending device flow")
	}
}

func TestSignInStoresOnlyVerifiedSessionAndRevokesOnSignOut(t *testing.T) {
	keyring.MockInit()
	var polls, revoked atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/device/code":
			deviceCode(w)
		case "/api/v1/auth/device/token":
			var body map[string]string
			if json.NewDecoder(r.Body).Decode(&body) != nil || body["device_code"] != "private-device-code" || body["client_id"] != desktopClient {
				t.Error("invalid device redemption")
			}
			if polls.Add(1) == 1 {
				w.WriteHeader(400)
				fmt.Fprint(w, `{"error":"slow_down"}`)
				return
			}
			fmt.Fprint(w, `{"access_token":"desktop-secret","token_type":"Bearer"}`)
		case "/api/v1/account/entitlements":
			if r.Header.Get("Authorization") != "Bearer desktop-secret" {
				t.Error("missing session proof")
			}
			fmt.Fprint(w, `{"user":{"id":"desktop-user"},"plan":{"id":"free"}}`)
		case "/api/v1/auth/sign-out":
			if r.Header.Get("Authorization") == "Bearer desktop-secret" {
				revoked.Add(1)
			}
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
		}
	}))
	defer server.Close()
	db, err := Storage.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	events := make(chan string, 4)
	core := &Shared.Core{DB: db}
	core.Notifier(func(name string, _ any) { events <- name })
	s := Service{Core: core}
	start, err := s.BeginSignIn(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	public, _ := json.Marshal(start)
	if strings.Contains(string(public), "private-device-code") || start.UserCode == "" {
		t.Fatal("invalid public sign-in result")
	}
	// First CheckSignIn: should return pending without hitting token endpoint (respecting initial interval)
	first, err := s.CheckSignIn()
	if err != nil || first.Status != "pending" || first.Interval != start.Interval {
		t.Fatalf("first poll should be pending with initial interval: %+v %v", first, err)
	}
	if polls.Load() != 0 {
		t.Fatal("first poll should not hit token endpoint")
	}
	// Advance nextPoll to now, second CheckSignIn should hit token endpoint and get slow_down
	s.pending.nextPoll = time.Now()
	second, err := s.CheckSignIn()
	if err != nil || second.Status != "pending" || second.Interval != start.Interval+5 {
		t.Fatalf("second poll should be pending with increased interval (slow_down): %+v %v", second, err)
	}
	if polls.Load() != 1 {
		t.Fatal("second poll should hit token endpoint once")
	}
	// Advance nextPoll again, third CheckSignIn should succeed
	s.pending.nextPoll = time.Now()
	end, err := s.CheckSignIn()
	if err != nil || end.Status != "approved" || end.Account.User.ID != "desktop-user" {
		t.Fatalf("approval: %+v %v", end, err)
	}
	select {
	case name := <-events:
		if name != Shared.EventAccountAuthenticated {
			t.Fatalf("unexpected account event %q", name)
		}
	default:
		t.Fatal("session activation did not notify dependent services")
	}
	if polls.Load() != 2 {
		t.Fatal("third poll should hit token endpoint again")
	}
	if key, _ := Keyring.GetFor(Shared.RouterProviderID); key != "desktop-secret" {
		t.Fatal("router did not select the session")
	}
	if id, _, _ := db.GetAppSetting(tenantSettingKey); id != "desktop-user" {
		t.Fatal("session activated before tenant verification")
	}
	if s.Entitlements("https://another.example").Error == nil {
		t.Fatal("session accepted a different issuer")
	}
	if res := s.DeleteKey(); !res.Ok || revoked.Load() != 1 {
		t.Fatal("desktop session was not revoked")
	}
	if s.GetKeyStatus().Status.HasKey || s.cachedAccount() != nil {
		t.Fatal("sign-out left local account state")
	}
}

func TestAuthFailureNeverReusesOfflineSnapshotOrFallsBackOnForbidden(t *testing.T) {
	keyring.MockInit()
	var status atomic.Int32
	var keyRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") == "asp_live_old" {
			keyRequests.Add(1)
			fmt.Fprint(w, `{"user":{"id":"key-owner"}}`)
			return
		}
		w.WriteHeader(int(status.Load()))
	}))
	defer server.Close()
	db, err := Storage.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := Service{Core: &Shared.Core{DB: db}}
	if !s.SaveKey("asp_live_old").Ok {
		t.Fatal("legacy key not stored")
	}
	cred := Keyring.RouterCredential{Token: "session", ServerURL: server.URL, UserID: "previous"}
	if err := Keyring.SaveSession(cred); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAccountEntitlements(`{"user":{"id":"previous"}}`, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	status.Store(503)
	if v := s.Entitlements(server.URL); v.Account == nil || !v.Account.Offline {
		t.Fatal("transient failure lost offline access")
	}
	status.Store(403)
	if v := s.Entitlements(server.URL); v.Error == nil || s.cachedAccount() != nil || keyRequests.Load() != 0 {
		t.Fatal("forbidden session bypassed verification")
	}
	status.Store(401)
	v := s.Entitlements(server.URL)
	// After session deletion due to 403, the legacy API key becomes the active credential.
	if v.Error != nil || v.Account == nil || v.Account.User.ID != "key-owner" {
		t.Fatal("legacy fallback was not proven online")
	}
	cred.UserID = "key-owner"
	if err := Keyring.SaveSession(cred); err != nil {
		t.Fatal(err)
	}
	if v := s.Entitlements(server.URL); v.Account == nil || v.Account.User.ID != "key-owner" || v.Account.Offline {
		t.Fatal("legacy fallback was not proven online")
	}
	if _, err := Keyring.GetSession(); !errors.Is(err, Keyring.ErrNotFound) {
		t.Fatal("invalid session still preferred over verified key")
	}
}

func TestCancelledPollCannotActivateAnAccount(t *testing.T) {
	keyring.MockInit()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/device/code":
			deviceCode(w)
		case "/api/v1/auth/device/token":
			deviceTokenPending(w)
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
		}
	}))
	defer server.Close()
	s := Service{}
	if _, err := s.BeginSignIn(server.URL); err != nil {
		t.Fatal(err)
	}
	done := make(chan Shared.SignInPoll, 1)
	go func() { result, _ := s.CheckSignIn(); done <- result }()
	// Wait a moment for the poll to be sent.
	time.Sleep(100 * time.Millisecond)
	s.CancelSignIn()
	poll := <-done
	if poll.Status != "pending" || s.GetKeyStatus().Status.HasKey {
		t.Fatal("cancelled poll changed credentials")
	}
}
