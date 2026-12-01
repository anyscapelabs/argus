package Keyring

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/zalando/go-keyring"
)

const service = "argus"

const AccountKeyRef = "account/key"
const SessionRef = "account/session"

type RouterCredential struct {
	Token     string `json:"token"`
	ServerURL string `json:"issuer,omitempty"` // empty for legacy service-account keys
	UserID    string `json:"userId,omitempty"`
}

func SaveSession(credential RouterCredential) error {
	encoded, err := json.Marshal(credential)
	if err != nil {
		return err
	}
	return SetSecret(SessionRef, string(encoded))
}

func GetSession() (RouterCredential, error) {
	raw, err := GetSecret(SessionRef)
	if err != nil {
		return RouterCredential{}, err
	}
	var credential RouterCredential
	if json.Unmarshal([]byte(raw), &credential) != nil || credential.Token == "" || credential.ServerURL == "" || credential.UserID == "" {
		return RouterCredential{}, errors.New("invalid session in secrets store")
	}
	return credential, nil
}

func GetRouterCredential() (RouterCredential, error) {
	credential, err := GetSession()
	if !errors.Is(err, ErrNotFound) {
		return credential, err
	}
	key, err := GetSecret(AccountKeyRef)
	return RouterCredential{Token: key}, err
}

// KeyFor returns the secret ref a provider authenticates with. The single
// argus-router provider uses the account key; per-provider refs are kept for
// backward compatibility with pre-router installs.
func KeyFor(providerID string) string {
	if providerID == "argus-router" {
		return AccountKeyRef
	}
	return Ref(providerID)
}

// ErrNotFound is returned when the secrets store has no value for a ref.
// It is distinct from a broken secrets store so callers can tell
// "not configured yet" apart from "storage is failing".
var ErrNotFound = errors.New("no value stored for this key")

func Ref(providerID string) string {
	return "provider/" + providerID + "/api_key"
}

func GetFor(providerID string) (string, error) {
	if providerID == "argus-router" {
		credential, err := GetRouterCredential()
		return credential.Token, err
	}
	return GetSecret(KeyFor(providerID))
}

func Set(providerID, key string) error {
	if err := keyring.Set(service, Ref(providerID), key); err != nil {
		return fmt.Errorf("secrets store refused the save: %w", err)
	}
	return nil
}

func Get(providerID string) (string, error) {
	v, err := keyring.Get(service, Ref(providerID))
	if err != nil {
		if errors.Is(err, keyring.ErrNotFound) {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("secrets store is unreachable: %w", err)
	}
	return v, nil
}

func Delete(providerID string) error {
	err := keyring.Delete(service, Ref(providerID))
	if err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return fmt.Errorf("secrets store refused the delete: %w", err)
	}
	return nil
}

func SetSecret(ref, v string) error {
	if err := keyring.Set(service, ref, v); err != nil {
		return fmt.Errorf("secrets store refused the save: %w", err)
	}
	return nil
}

func GetSecret(ref string) (string, error) {
	v, err := keyring.Get(service, ref)
	if err != nil {
		if errors.Is(err, keyring.ErrNotFound) {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("secrets store is unreachable: %w", err)
	}
	return v, nil
}

func DeleteSecret(ref string) error {
	err := keyring.Delete(service, ref)
	if err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return fmt.Errorf("secrets store refused the delete: %w", err)
	}
	return nil
}
