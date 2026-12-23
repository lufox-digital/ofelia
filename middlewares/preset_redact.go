// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package middlewares

import (
	"errors"
	"net/url"
	"strings"
)

// redactedPart stands for what RedactPreset removes.
const redactedPart = "redacted"

var errInvalidPresetURL = errors.New("invalid URL")

// validatePresetURL is ValidateWebhookURL for a preset URL. The error for one
// that does not parse gives no reason, because the reason quotes the URL.
func validatePresetURL(rawURL string) error {
	if _, err := url.Parse(rawURL); err != nil {
		return errInvalidPresetURL
	}
	return ValidateWebhookURL(rawURL)
}

// RedactPreset returns a preset specification for logs, errors and the web
// API. A remote preset can carry credentials, so a URL loses its user info and
// its query, and a GitHub shorthand its query; the whole query goes, because a
// token can also be a name without a value. A URL that does not parse is
// replaced. Preset names and file paths are returned as they are.
func RedactPreset(spec string) string {
	if !strings.Contains(spec, "://") {
		if path, _, ok := strings.Cut(spec, "?"); ok && strings.HasPrefix(spec, "gh:") {
			return path + "?" + redactedPart
		}
		return spec
	}
	u, err := url.Parse(spec)
	if err != nil {
		return "(invalid URL)"
	}
	u.User = nil
	u.Fragment, u.RawFragment = "", ""
	if u.RawQuery != "" {
		u.RawQuery = redactedPart
	}
	return u.String()
}
