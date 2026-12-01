package secrets

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

var (
	knownKeys = []string{
		"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY",
		"OPENROUTER_API_KEY", "GROQ_API_KEY", "MISTRAL_API_KEY", "DEEPSEEK_API_KEY",
		"TOGETHER_API_KEY", "XAI_API_KEY", "AZURE_OPENAI_API_KEY", "OLLAMA_HOST",
		"OLLAMA_API_KEY", "GITHUB_TOKEN", "GH_TOKEN", "ARGUS_MODEL", "ARGUS_MODE",
		"ARGUS_PROVIDERS_CONFIG", "ARGUS_STRICT_ENV", "ARGUS_HOME", "ARGUS_ENV_FILE",
		"ARGUS_LOG", "OLLAMA_CONTEXT_LENGTH",
	}

	mu       sync.RWMutex
	loaded   = map[string]string{}
	pristine = map[string]bool{}

	secretValuePatterns = []*regexp.Regexp{
		regexp.MustCompile(`sk-[A-Za-z0-9_\-]{16,}`),
		regexp.MustCompile(`sk-ant-[A-Za-z0-9_\-]{16,}`),
		regexp.MustCompile(`ghp_[A-Za-z0-9]{20,}`),
		regexp.MustCompile(`gho_[A-Za-z0-9]{20,}`),
		regexp.MustCompile(`ghu_[A-Za-z0-9]{20,}`),
		regexp.MustCompile(`ghs_[A-Za-z0-9]{20,}`),
		regexp.MustCompile(`ghr_[A-Za-z0-9]{20,}`),
		regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`),
		regexp.MustCompile(`xox[baprs]-[A-Za-z0-9\-]{10,}`),
		regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
		regexp.MustCompile(`ASIA[0-9A-Z]{16}`),
		regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`),
		regexp.MustCompile(`AIza[0-9A-Za-z_\-]{20,}`),
		regexp.MustCompile(`(?i)(api[_-]?key|secret|token|password|passwd)\s*[:=]\s*["']?[A-Za-z0-9_\-\.]{12,}`),
		regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9_\-\.=]{12,}`),
	}
)

func KnownKeys() []string {
	out := append([]string(nil), knownKeys...)
	sort.Strings(out)
	return out
}

func Load(paths ...string) error {
	for _, p := range paths {
		if p == "" {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		parseDotEnv(string(data))
	}
	return nil
}

func parseDotEnv(s string) {
	lines := strings.Split(s, "\n")
	mu.Lock()
	defer mu.Unlock()
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export ") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			continue
		}
		key := strings.TrimSpace(line[:eq])
		val := strings.TrimSpace(line[eq+1:])
		if len(val) >= 2 {
			if (val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'') {
				val = val[1 : len(val)-1]
			}
		}
		if key == "" {
			continue
		}
		if v, exists := os.LookupEnv(key); exists && v != "" {
			pristine[key] = true
			continue
		}
		if existing, already := loaded[key]; already && existing != "" {
			continue
		}
		loaded[key] = val
	}
}

func Get(key string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	mu.RLock()
	defer mu.RUnlock()
	return loaded[key]
}

func Set(key, val string) {
	mu.Lock()
	loaded[key] = val
	mu.Unlock()
}

func IsSet(key string) bool { return Get(key) != "" }

func StrictEnv() bool {
	v := strings.ToLower(strings.TrimSpace(Get("ARGUS_STRICT_ENV")))
	return v == "1" || v == "true" || v == "yes"
}

func EnvFile() string {
	if p := Get("ARGUS_ENV_FILE"); p != "" {
		return p
	}
	return ".env"
}

func ArgusHome() string {
	if p := Get("ARGUS_HOME"); p != "" {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".argus")
	}
	return ".argus"
}

var envRef = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}|\$([A-Za-z_][A-Za-z0-9_]*)`)

func Resolve(value string) string {
	if value == "" {
		return ""
	}
	if strings.HasPrefix(value, "env:") {
		return Get(strings.TrimSpace(strings.TrimPrefix(value, "env:")))
	}
	matches := envRef.FindAllStringSubmatchIndex(value, -1)
	if len(matches) == 0 {
		return value
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		b.WriteString(value[last:m[0]])
		name := ""
		if m[2] >= 0 {
			name = value[m[2]:m[3]]
		} else if m[4] >= 0 {
			name = value[m[4]:m[5]]
		}
		b.WriteString(Get(name))
		last = m[1]
	}
	b.WriteString(value[last:])
	return b.String()
}

func IsEnvReference(value string) bool {
	v := strings.TrimSpace(value)
	if v == "" {
		return true
	}
	if strings.HasPrefix(v, "env:") {
		return true
	}
	return envRef.MatchString(v)
}

func ContainsSecret(s string) bool {
	if s == "" {
		return false
	}
	for _, re := range secretValuePatterns {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}

func ScanSecrets(s string) []string {
	var hits []string
	for _, re := range secretValuePatterns {
		if m := re.FindString(s); m != "" {
			hits = append(hits, redactMatch(m))
		}
	}
	return hits
}

func redactMatch(m string) string {
	if len(m) <= 8 {
		return strings.Repeat("*", len(m))
	}
	return m[:4] + strings.Repeat("*", len(m)-8) + m[len(m)-4:]
}

func Redact(s string) string {
	out := s
	for _, re := range secretValuePatterns {
		out = re.ReplaceAllStringFunc(out, func(m string) string { return "[REDACTED]" })
	}
	for _, key := range knownKeys {
		if v := Get(key); v != "" && len(v) >= 4 {
			out = strings.ReplaceAll(out, v, "[REDACTED]")
		}
	}
	mu.RLock()
	for _, v := range loaded {
		if len(v) >= 4 {
			out = strings.ReplaceAll(out, v, "[REDACTED]")
		}
	}
	mu.RUnlock()
	for _, kv := range os.Environ() {
		eq := strings.IndexByte(kv, '=')
		if eq < 0 {
			continue
		}
		name := strings.ToUpper(kv[:eq])
		val := kv[eq+1:]
		if len(val) < 4 {
			continue
		}
		if strings.Contains(name, "KEY") || strings.Contains(name, "SECRET") || strings.Contains(name, "TOKEN") || strings.Contains(name, "PASSWORD") || strings.Contains(name, "PASSWD") || strings.HasSuffix(name, "PASS") || strings.Contains(name, "API") {
			out = strings.ReplaceAll(out, val, "[REDACTED]")
		}
	}
	return out
}

func IsProtectedPath(p string) bool {
	low := strings.ToLower(filepath.Clean(p))
	base := strings.ToLower(filepath.Base(low))
	if base == ".env" || strings.HasPrefix(base, ".env.") || base == ".envrc" {
		return true
	}
	protected := []string{
		".git", ".ssh", ".aws", ".gnupg", ".kube", ".docker", ".argus",
		"id_rsa", "id_ed25519", "credentials", ".npmrc", ".pypirc", ".netrc",
		"secrets", ".secrets", "secret", ".secret",
	}
	for _, name := range protected {
		if base == name || strings.HasPrefix(base, name+".") {
			return true
		}
		if name == "secret" || name == "secrets" {
			if strings.HasPrefix(base, name) {
				return true
			}
		}
		if strings.Contains(low, string(filepath.Separator)+name+string(filepath.Separator)) {
			return true
		}
		if strings.HasSuffix(low, string(filepath.Separator)+name) {
			return true
		}
	}
	return false
}
