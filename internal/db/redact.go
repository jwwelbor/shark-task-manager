package db

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
)

var (
	authKeyPattern     = regexp.MustCompile(`(?i)(^|[?&#\s"';,():\[{<])([^=&#\s"';,()?]+)=`)
	bearerTokenPattern = regexp.MustCompile(`(?i)(\bbearer\s+)([^\s&"';,()]+)`)
)

const redactedValue = "[REDACTED]"

func isAuthTokenKey(rawKey string) bool {
	key, err := url.QueryUnescape(rawKey)
	if err != nil {
		key = rawKey
	}
	return strings.EqualFold(key, "authToken") ||
		strings.EqualFold(key, "auth_token") ||
		strings.EqualFold(key, "jwt")
}

func redactRawQuery(rawQuery string) (string, bool) {
	parts := strings.Split(rawQuery, "&")
	changed := false
	for i, part := range parts {
		eqIdx := strings.IndexByte(part, '=')
		if eqIdx <= 0 {
			continue
		}
		key := part[:eqIdx]
		val := part[eqIdx+1:]
		if isAuthTokenKey(key) && val != redactedValue {
			parts[i] = key + "=" + redactedValue
			changed = true
		}
	}
	if !changed {
		return rawQuery, false
	}
	return strings.Join(parts, "&"), true
}

// findAuthValueEnd scans from immediately after "key=" to the end of the credential value.
// For malformed or quoted URLs (e.g. odd quotes, "Bearer <tok>", commas, semicolons, parens),
// it consumes until the next '&', '#', newline, or a Go url.Error closing delimiter ('": ').
func findAuthValueEnd(s string, valStart int) int {
	for i := valStart; i < len(s); i++ {
		ch := s[i]
		if ch == '&' || ch == '#' || ch == '\r' || ch == '\n' {
			return i
		}
		if ch == '"' && i+1 < len(s) && s[i+1] == ':' {
			return i
		}
	}
	return len(s)
}

func redactAuthParamsInString(s string) string {
	matches := authKeyPattern.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s
	}

	var b strings.Builder
	cursor := 0
	changed := false
	for _, m := range matches {
		keyStart, keyEnd := m[4], m[5]
		valStart := m[1] // byte immediately after '='
		if valStart < cursor {
			continue
		}
		if !isAuthTokenKey(s[keyStart:keyEnd]) {
			continue
		}
		valEnd := findAuthValueEnd(s, valStart)
		if valStart == valEnd || s[valStart:valEnd] == redactedValue {
			continue
		}
		b.WriteString(s[cursor:valStart])
		b.WriteString(redactedValue)
		cursor = valEnd
		changed = true
	}
	if !changed {
		return s
	}
	b.WriteString(s[cursor:])
	return b.String()
}

func redactBearerTokens(s string) string {
	return bearerTokenPattern.ReplaceAllString(s, "${1}"+redactedValue)
}

// RedactDatabaseURL replaces authToken, auth_token, and jwt query parameter values
// (plus URL userinfo passwords and Authorization Bearer values) with [REDACTED].
// It handles valid URLs with %-encoded keys/values as well as malformed URLs and embedded error strings.
func RedactDatabaseURL(raw string) string {
	out := raw
	if u, err := url.Parse(raw); err == nil {
		changed := false
		if u.RawQuery != "" {
			if redactedQuery, qChanged := redactRawQuery(u.RawQuery); qChanged {
				u.RawQuery = redactedQuery
				changed = true
			}
		}
		if u.User != nil {
			if _, hasPass := u.User.Password(); hasPass {
				u.User = url.UserPassword(u.User.Username(), redactedValue)
				changed = true
			}
		}
		if changed {
			out = strings.ReplaceAll(u.String(), url.PathEscape(redactedValue), redactedValue)
		}
	}
	return redactBearerTokens(redactAuthParamsInString(out))
}

// RedactAuthTokenInError removes authToken, auth_token, jwt, and Bearer values from an error message.
// If no redaction occurs, err is returned unchanged so errors.Is and errors.As remain intact.
// If redaction occurs, a new error is returned so the wrapped raw token cannot be unwrapped.
func RedactAuthTokenInError(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	redacted := RedactDatabaseURL(msg)
	if redacted == msg {
		return err
	}
	return errors.New(redacted)
}
