package safety

import "argus-code/internal/secrets"

func ScanSecrets(s string) []string { return secrets.ScanSecrets(s) }

func ContainsSecret(s string) bool { return secrets.ContainsSecret(s) }
