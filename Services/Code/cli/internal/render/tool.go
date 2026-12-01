package render

import "strings"

func ToolCard(name, input string) string { return name + " " + truncate(input, 120) }

func Diff(s string) string { return s }

func truncate(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}
