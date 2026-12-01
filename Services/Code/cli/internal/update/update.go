package update

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

type Info struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	Available bool   `json:"available"`
	Source    string `json:"source"`
}

func Check(ctx context.Context, current string) Info {
	info := Info{Current: current}
	url := updateURL()
	if url == "" {
		return info
	}
	info.Source = url
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return info
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return info
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return info
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	latest := parseLatest(string(data))
	if latest == "" {
		return info
	}
	info.Latest = latest
	info.Available = newer(latest, current)
	return info
}

func updateURL() string {
	if v := os.Getenv("ARGUS_UPDATE_URL"); v != "" {
		return v
	}
	if repo := os.Getenv("ARGUS_REPO"); repo != "" {
		return "https://api.github.com/repos/" + strings.Trim(repo, "/") + "/releases/latest"
	}
	return ""
}

func parseLatest(body string) string {
	body = strings.TrimSpace(body)
	var rel struct {
		TagName string `json:"tag_name"`
		Version string `json:"version"`
		Name    string `json:"name"`
	}
	if json.Unmarshal([]byte(body), &rel) == nil {
		for _, v := range []string{rel.TagName, rel.Version, rel.Name} {
			if v != "" {
				return strings.TrimPrefix(v, "v")
			}
		}
	}
	if strings.HasPrefix(body, "v") {
		return strings.TrimPrefix(strings.Fields(body)[0], "v")
	}
	if body != "" && !strings.Contains(body, " ") && !strings.Contains(body, "{") {
		return strings.TrimPrefix(body, "v")
	}
	return ""
}

func newer(latest, current string) bool {
	l := parseVer(latest)
	c := parseVer(current)
	for i := 0; i < 3; i++ {
		if l[i] != c[i] {
			return l[i] > c[i]
		}
	}
	return false
}

func parseVer(v string) [3]int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	parts := strings.SplitN(v, "-", 2)
	nums := strings.Split(parts[0], ".")
	var out [3]int
	for i := 0; i < 3 && i < len(nums); i++ {
		n, _ := strconv.Atoi(strings.TrimSpace(nums[i]))
		out[i] = n
	}
	return out
}
