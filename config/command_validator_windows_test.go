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

		"traversal, backslashes":                    {`..\..\compose.yaml`, "dangerous pattern"},
		"traversal, mixed separators":               {`C:\srv\../..\compose.yaml`, "dangerous pattern"},
		"sensitive prefix, backslashes":             {`\etc\passwd`, "sensitive directory"},
		"drive-relative":                            {"C:compose.yaml", "invalid characters"},
		"alternate data stream":                     {`C:\srv\compose.yaml:stream`, "invalid characters"},
		"two-letter drive":                          {`CD:\compose.yaml`, "invalid characters"},
		"space":                                     {`C:\Program Files\compose.yaml`, "invalid characters"},
		"percent variable":                          {`%TEMP%\compose.yaml`, "invalid characters"},
		"extended-length prefix":                    {`\\?\C:\compose.yaml`, "network share or device"},
		"network share":                             {`\\evil.example\s\compose.yaml`, "network share or device"},
		"network share, forward slashes":            {`//evil.example/s/compose.yaml`, "network share or device"},
		"network share, mixed separators":           {`/\evil.example\s\compose.yaml`, "network share or device"},
		"device namespace":                          {`\\.\pipe\docker_engine`, "network share or device"},
		"NT object namespace, share":                {`\??\UNC\evil.example\s\compose.yaml`, "network share or device"},
		"NT object namespace, drive":                {"/??/C:/compose.yaml", "network share or device"},
		"server without share":                      {`\\evil.example`, "network share or device"},
		"device namespace, forward slashes":         {`//./pipe/docker_engine`, "network share or device"},
		"parent element":                            {`C:\srv\..\Windows\win.ini`, "sensitive directory"},
		"one parent element":                        {`..\compose.yaml`, ""},
		"parent element into docker data":           {`C:\srv\..\ProgramData\docker\x.yaml`, "sensitive directory"},
		"parent element, drive":                     {`C:\srv\shop\..\shared\compose.yaml`, ""},
		"parent element above the drive root":       {`C:\..\Windows\win.ini`, "sensitive directory"},
		"parent elements above the drive root":      {`C:\srv\.\..\..\Windows\win.ini`, "dangerous pattern"},
		"docker data above the drive root":          {`C:/../ProgramData/docker/x.yaml`, "sensitive directory"},
		"unix prefix on a drive, above the root":    {`C:\..\etc\passwd`, ""},
		"dev directory on a drive":                  {`C:\dev\shop\compose.yaml`, ""},
		"etc directory on another drive":            {`D:\etc\x.yaml`, ""},
		"windows directory below a relative parent": {`..\Windows\build\compose.yaml`, ""},
		"parent elements after a drive, relative":   {`..\.\..\Windows\win.ini`, "dangerous pattern"},
		"reserved name":                             {`C:\srv\CON`, "reserved device"},
		"reserved name with extension":              {`C:\srv\COM1.yaml`, "reserved device"},
		"reserved name, lower case":                 {`C:\srv\nul.txt`, "reserved device"},
		"reserved name, zero port":                  {`C:\srv\lpt0.yaml`, "reserved device"},
		"reserved name, superscript port":           {"C:\\srv\\COM¹.yaml", "reserved device"},
		"reserved name as directory":                {`C:\srv\AUX\compose.yaml`, "reserved device"},
		"reserved name, relative":                   {`prn`, "reserved device"},
		"console input":                             {`C:\srv\CONIN$`, "reserved device"},
		"name starting like a device":               {`C:\srv\console.yaml`, ""},
		"device name with more digits":              {`C:\srv\COM10.yaml`, ""},
		"windows directory":                         {`C:\Windows\System32\drivers\etc\hosts`, "sensitive directory"},
		"windows directory, other case":             {`c:/WINDOWS/win.ini`, "sensitive directory"},
		"windows directory, other drive":            {`D:\Windows\win.ini`, "sensitive directory"},
		"windows directory, no drive":               {`\Windows\win.ini`, "sensitive directory"},
		"windows directory, trailing dot":           {`C:\Windows.\win.ini`, "sensitive directory"},
		"windows directory itself":                  {`C:\Windows`, "sensitive directory"},
		"docker program data":                       {`C:\ProgramData\docker\config\daemon.json`, "sensitive directory"},
		"docker program data, other case":           {`C:\programdata\Docker\compose.yaml`, "sensitive directory"},
		"name starting like windows":                {`C:\Windowsfoo\compose.yaml`, ""},
		"other program data":                        {`C:\ProgramData\shop\compose.yaml`, ""},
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

// ValidateLocalPath runs before the compose loader opens a registration's
// paths, so a drive-relative device name must not pass it.
func TestValidateLocalPath_WindowsDriveRelativeDevice(t *testing.T) {
	t.Parallel()
	v := NewCommandValidator()
	for _, path := range []string{"C:NUL", "C:CON", "c:com1.yaml", `C:\srv\CON`} {
		err := v.ValidateLocalPath(path)
		if err == nil || !strings.Contains(err.Error(), "reserved device") {
			t.Errorf("ValidateLocalPath(%q) = %v, want an error containing %q", path, err, "reserved device")
		}
	}
	for _, path := range []string{"C:compose.yaml", `C:\srv\console.yaml`} {
		if err := v.ValidateLocalPath(path); err != nil {
			t.Errorf("ValidateLocalPath(%q) = %v, want no error", path, err)
		}
	}
}
