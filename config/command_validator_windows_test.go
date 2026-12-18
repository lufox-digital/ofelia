// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package config

import (
	"strings"
	"testing"
)

// A Windows path has a drive letter and backslashes, and %TEMP% may be in 8.3
// form (RUNNER~1). Everything the validator refuses on Unix stays refused.
func TestValidateFilePath_Windows(t *testing.T) {
	t.Parallel()
	v := NewCommandValidator()

	for name, tc := range map[string]struct {
		path    string
		wantErr string
	}{
		"drive, backslashes":     {`C:\srv\shop\compose.yaml`, ""},
		"drive, forward slashes": {"C:/srv/shop/compose.yaml", ""},
		"drive root":             {`C:\`, ""},
		"relative, backslashes":  {`shop\compose.yaml`, ""},
		"short name":             {`C:\Users\RUNNER~1\compose.yaml`, ""},
		"network share":          {`\\server\share\compose.yaml`, ""},

		"traversal, backslashes":        {`..\..\compose.yaml`, "dangerous pattern"},
		"traversal, mixed separators":   {`C:\srv\../..\compose.yaml`, "dangerous pattern"},
		"sensitive prefix, backslashes": {`\etc\passwd`, "sensitive directory"},
		"drive-relative":                {"C:compose.yaml", "invalid characters"},
		"alternate data stream":         {`C:\srv\compose.yaml:stream`, "invalid characters"},
		"two-letter drive":              {`CD:\compose.yaml`, "invalid characters"},
		"space":                         {`C:\Program Files\compose.yaml`, "invalid characters"},
		"percent variable":              {`%TEMP%\compose.yaml`, "invalid characters"},
		"extended-length prefix":        {`\\?\C:\compose.yaml`, "invalid characters"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := v.ValidateFilePath(tc.path)
			switch {
			case tc.wantErr == "" && err != nil:
				t.Errorf("ValidateFilePath(%q) = %v, want no error", tc.path, err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Errorf("ValidateFilePath(%q) = %v, want an error containing %q", tc.path, err, tc.wantErr)
			}
		})
	}
}
