package db

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
)

var authTokenParamPattern = regexp.MustCompile("(?i)(^|[?&\\s\"';,()])([^=&#\\s\"';,()?]+)=([^&#\\s\"';,()?]+)")

const redactedValue = "[REDACTED]"

func isAuthTokenKey(rawKey string) bool {
	key, err := url.QueryUnescape(rawKey)
	if err != nil {
		key = rawKey
	}
	return strings.EqualFold(key, "authToken") || strings.EqualFold(key, "auth_token")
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

func redactAuthParamsInString(s string) string {
	matches := authTokenParamPattern.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s
	}

	var b strings.Builder
	cursor := 0
	changed := false
	for _, m := range matches {
		keyStart, keyEnd := m[4], m[5]
		valStart, valEnd := m[6], m[7]
		key := s[keyStart:keyEnd]
		val := s[valStart:valEnd]
		if !isAuthTokenKey(key) || val == redactedValue {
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

// RedactDatabaseURL replaces authToken and auth_token query parameter values with [REDACTED].
// It handles valid URLs with %-encoded keys/values as well as malformed URLs and embedded error strings.
func RedactDatabaseURL(raw string) string {
	out := raw
	if u, err := url.Parse(raw); err == nil && u.RawQuery != "" {
		if redactedQuery, changed := redactRawQuery(u.RawQuery); changed {
			u.RawQuery = redactedQuery
			out = u.String()
		}
	}
	return redactAuthParamsInString(out)
}

// RedactAuthTokenInError removes authToken/auth_token values from an error message.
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
