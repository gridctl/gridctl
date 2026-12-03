package logging

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Patterns that match sensitive values in log output.
// Each pattern uses a capture group to preserve the prefix (e.g., "Bearer ")
// while replacing only the secret value with [REDACTED].
// authHeaderPattern is the Authorization header matcher. Its replacement
// skips gridctl's own needs-auth hint and redacts every other value.
var authHeaderPattern = regexp.MustCompile(`(?i)(Authorization:\s*)\S+(\s+\S+)?`)

// gridctlAuthHintPrefix is the fixed text after the colon in
// NeedsAuthError. Nothing after it is a secret. The exemption is this
// literal only, so a header value that merely starts with "run" is still
// redacted.
const gridctlAuthHintPrefix = "run 'gridctl auth login "

var defaultRedactPatterns = []*regexp.Regexp{
	regexp.MustCompile(`gca2a_[ct]1_[A-Za-z0-9_-]{43}`),
	authHeaderPattern,
	regexp.MustCompile(`(?i)(Bearer\s+)\S+`),
	regexp.MustCompile(`(?i)((?:password|passwd|secret|api[_-]?key|token|credentials?|auth[_-]?token)\s*[=:]\s*)\S+`),
}

// RedactingHandler is a slog.Handler that redacts sensitive values from all
// log records before forwarding them to an inner handler. It scans string
// values in the log message and all attributes for patterns that look like
// secrets (bearer tokens, authorization headers, passwords, API keys).
type RedactingHandler struct {
	inner        slog.Handler
	patterns     []*regexp.Regexp
	redactValues []string // exact string values to redact (sorted longest-first)
}

// NewRedactingHandler wraps an inner handler with secret redaction.
func NewRedactingHandler(inner slog.Handler) *RedactingHandler {
	return &RedactingHandler{
		inner:    inner,
		patterns: defaultRedactPatterns,
	}
}

// RegisterRedactValues adds exact string values that should be redacted in logs.
// Values are sorted longest-first to avoid partial matches.
// This method creates a new slice to avoid data races with concurrent Handle() calls.
func (h *RedactingHandler) RegisterRedactValues(values []string) {
	// Build new slice: existing + new, deduplicated
	seen := make(map[string]bool, len(h.redactValues)+len(values))
	merged := make([]string, 0, len(h.redactValues)+len(values))
	for _, v := range h.redactValues {
		if v != "" && !seen[v] {
			merged = append(merged, v)
			seen[v] = true
		}
	}
	for _, v := range values {
		if v != "" && !seen[v] {
			merged = append(merged, v)
			seen[v] = true
		}
	}
	// Sort longest-first to prevent partial replacement
	sort.Slice(merged, func(i, j int) bool {
		return len(merged[i]) > len(merged[j])
	})
	// Atomic swap: assign new slice (safe for concurrent readers)
	h.redactValues = merged
}

// Enabled delegates to the inner handler.
func (h *RedactingHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

// Handle redacts sensitive values in the record before forwarding.
func (h *RedactingHandler) Handle(ctx context.Context, r slog.Record) error {
	// Redact message
	r.Message = h.redactString(r.Message)

	// Build new attrs with redacted values
	var redacted []slog.Attr
	r.Attrs(func(a slog.Attr) bool {
		redacted = append(redacted, h.redactAttr(a))
		return true
	})

	// Create a new record with redacted attrs
	newRecord := slog.NewRecord(r.Time, r.Level, r.Message, r.PC)
	newRecord.AddAttrs(redacted...)

	return h.inner.Handle(ctx, newRecord)
}

// WithAttrs returns a new handler with redacted persistent attributes.
func (h *RedactingHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	redacted := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		redacted[i] = h.redactAttr(a)
	}
	return &RedactingHandler{
		inner:        h.inner.WithAttrs(redacted),
		patterns:     h.patterns,
		redactValues: h.redactValues,
	}
}

// WithGroup returns a new handler with the given group name.
func (h *RedactingHandler) WithGroup(name string) slog.Handler {
	return &RedactingHandler{
		inner:        h.inner.WithGroup(h.redactString(name)),
		patterns:     h.patterns,
		redactValues: h.redactValues,
	}
}

// redactAttr redacts sensitive values in an attribute.
func (h *RedactingHandler) redactAttr(a slog.Attr) slog.Attr {
	a.Key = h.redactString(a.Key)
	a.Value = a.Value.Resolve()
	switch a.Value.Kind() {
	case slog.KindString:
		return slog.String(a.Key, h.redactString(a.Value.String()))
	case slog.KindGroup:
		attrs := a.Value.Group()
		redacted := make([]slog.Attr, len(attrs))
		for i, ga := range attrs {
			redacted[i] = h.redactAttr(ga)
		}
		return slog.Group(a.Key, attrsToAny(redacted)...)
	case slog.KindAny:
		return h.redactAnyAttr(a)
	default:
		return a
	}
}

// redactAnyAttr handles KindAny values like []string (used for command arrays),
// maps (used for env vars), and error types.
func (h *RedactingHandler) redactAnyAttr(a slog.Attr) slog.Attr {
	v := a.Value.Any()
	switch val := v.(type) {
	case []string:
		redacted := make([]string, len(val))
		for i, s := range val {
			redacted[i] = h.redactString(s)
		}
		return slog.Any(a.Key, redacted)
	case map[string]string:
		redacted := make(map[string]string, len(val))
		for k, v := range val {
			if isSensitiveKey(k) {
				redacted[h.redactString(k)] = "[REDACTED]"
			} else {
				redacted[h.redactString(k)] = h.redactString(v)
			}
		}
		return slog.Any(a.Key, redacted)
	case error:
		return slog.String(a.Key, h.redactString(val.Error()))
	case fmt.Stringer:
		return slog.String(a.Key, h.redactString(val.String()))
	default:
		// Preserve ordinary structured attributes. If a nested value or field
		// name contains a secret, pass only its sanitized representation onward.
		if b, err := json.Marshal(v); err == nil {
			if clean := h.redactString(string(b)); clean != string(b) {
				return slog.String(a.Key, clean)
			}
		}
		return a
	}
}

// redactString applies all redaction patterns and exact value matches to a string.
func (h *RedactingHandler) redactString(s string) string {
	s = applyRedactPatterns(h.patterns, s)
	for _, v := range h.redactValues {
		s = strings.ReplaceAll(s, v, "[REDACTED]")
	}
	return applySensitiveValues(s)
}

var (
	sensitiveMu     sync.RWMutex
	sensitiveValues []string
)

// RegisterSensitiveValues adds exact values to the process-wide redaction
// registry. Both slog records and RedactString apply the registry after
// their pattern pass. Values are deduplicated and ordered longest-first.
// Empty values are ignored. A one-character secret over-redacts; providers
// should not return such values, and there is no length floor.
func RegisterSensitiveValues(values ...string) {
	sensitiveMu.Lock()
	defer sensitiveMu.Unlock()
	seen := make(map[string]bool, len(sensitiveValues)+len(values))
	merged := make([]string, 0, len(sensitiveValues)+len(values))
	for _, v := range sensitiveValues {
		if v != "" && !seen[v] {
			merged = append(merged, v)
			seen[v] = true
		}
	}
	for _, v := range values {
		if v != "" && !seen[v] {
			merged = append(merged, v)
			seen[v] = true
		}
	}
	sort.Slice(merged, func(i, j int) bool {
		return len(merged[i]) > len(merged[j])
	})
	sensitiveValues = merged
}

// SensitiveValues returns a copy of the process-wide exact-value registry.
func SensitiveValues() []string {
	sensitiveMu.RLock()
	defer sensitiveMu.RUnlock()
	return append([]string(nil), sensitiveValues...)
}

func applySensitiveValues(s string) string {
	sensitiveMu.RLock()
	values := sensitiveValues
	sensitiveMu.RUnlock()
	for _, v := range values {
		s = strings.ReplaceAll(s, v, "[REDACTED]")
	}
	return s
}

// RedactString applies the default redaction patterns and the process-wide
// exact-value registry to a string. Use this for redacting secrets in
// non-slog output (for example, trace attributes).
func RedactString(s string) string {
	return applySensitiveValues(applyRedactPatterns(defaultRedactPatterns, s))
}

// applyRedactPatterns applies the same replacements RedactString and the
// slog handler use. The Authorization pattern keeps gridctl's hint and
// redacts every other match.
func applyRedactPatterns(patterns []*regexp.Regexp, s string) string {
	for _, p := range patterns {
		if p == authHeaderPattern {
			s = redactAuthHeader(p, s)
			continue
		}
		s = p.ReplaceAllString(s, "${1}[REDACTED]")
	}
	return s
}

func redactAuthHeader(re *regexp.Regexp, s string) string {
	locs := re.FindAllStringSubmatchIndex(s, -1)
	if len(locs) == 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	last := 0
	for _, loc := range locs {
		if len(loc) < 4 || loc[2] < 0 || loc[3] < 0 {
			b.WriteString(s[last:loc[1]])
			last = loc[1]
			continue
		}
		b.WriteString(s[last:loc[0]])
		if strings.HasPrefix(s[loc[3]:], gridctlAuthHintPrefix) {
			b.WriteString(s[loc[0]:loc[1]])
		} else {
			b.WriteString(s[loc[2]:loc[3]])
			b.WriteString("[REDACTED]")
		}
		last = loc[1]
	}
	b.WriteString(s[last:])
	return b.String()
}

// MatchesRedactPattern reports whether s matches any default redaction
// pattern. It does not consult the process-wide exact-value registry: a
// match there would confirm a guessed secret, and the registry is empty in
// the stackless CLI process. Callers that refuse credential-shaped input
// use this predicate so a refusal never depends on resolved secrets.
func MatchesRedactPattern(s string) bool {
	for _, p := range defaultRedactPatterns {
		if p.MatchString(s) {
			return true
		}
	}
	return false
}

// attrsToAny converts []slog.Attr to []any for slog.Group().
func attrsToAny(attrs []slog.Attr) []any {
	result := make([]any, len(attrs))
	for i, a := range attrs {
		result[i] = a
	}
	return result
}

// RedactEnv returns a copy of the env map with sensitive values redacted.
// Keys matching common secret patterns have their values replaced with [REDACTED].
func RedactEnv(env map[string]string) map[string]string {
	if env == nil {
		return nil
	}
	redacted := make(map[string]string, len(env))
	for k, v := range env {
		if isSensitiveKey(k) {
			redacted[k] = "[REDACTED]"
		} else {
			redacted[k] = v
		}
	}
	return redacted
}

var sensitiveKeyPattern = regexp.MustCompile(`(?i)(password|passwd|secret|token|key|credential|auth|api[_-]?key)`)

// isSensitiveKey returns true if the key name suggests it holds a secret.
func isSensitiveKey(key string) bool {
	return sensitiveKeyPattern.MatchString(strings.ToLower(key))
}
