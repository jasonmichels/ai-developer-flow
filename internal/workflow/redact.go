package workflow

import (
	"os"
	"regexp"
	"strings"
)

var tokenPattern = regexp.MustCompile(`(?i)(glpat-[A-Za-z0-9_-]{8,}|sk-[A-Za-z0-9_-]{12,}|bearer\s+[A-Za-z0-9._~+/-]{8,}|(?:password|api[_-]?key|access[_-]?token)\s*[:=]\s*[^\s,;"']{6,})`)

func Redact(s string) string {
	for _, e := range os.Environ() {
		k, v, ok := strings.Cut(e, "=")
		if ok && len(v) >= 8 && (strings.Contains(k, "TOKEN") || strings.Contains(k, "SECRET") || strings.Contains(k, "PASSWORD") || strings.Contains(k, "API_KEY")) {
			s = strings.ReplaceAll(s, v, "[REDACTED]")
		}
	}
	return tokenPattern.ReplaceAllString(s, "[REDACTED]")
}
