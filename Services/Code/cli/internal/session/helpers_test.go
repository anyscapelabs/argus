package session

import (
	"strings"

	"argus-code/internal/provider"
)

func msgUser(s string) provider.Message { return provider.Message{Role: provider.RoleUser, Text: s} }

func contains(s, sub string) bool { return strings.Contains(s, sub) }
