// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package config

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// An 8.3 short name reaches the same directory as its long name, so
// C:\PROGRA~3\docker must be refused like C:\ProgramData\docker.
func TestValidateFilePath_WindowsShortNameOfSensitiveDirectory(t *testing.T) {
	t.Parallel()
	programData := os.Getenv("ProgramData")
	if programData == "" {
		programData = `C:\ProgramData`
	}
	long, err := syscall.UTF16PtrFromString(programData)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, syscall.MAX_PATH)
	n, err := syscall.GetShortPathName(long, &buf[0], uint32(len(buf)))
	if err != nil {
		t.Fatalf("GetShortPathName(%q): %v", programData, err)
	}
	short := syscall.UTF16ToString(buf[:n])
	if strings.EqualFold(short, programData) {
		t.Skipf("the volume of %s keeps no 8.3 names", programData)
	}
	path := filepath.Join(short, "docker", "config", "daemon.json")
	err = NewCommandValidator().ValidateFilePath(path)
	if err == nil || !strings.Contains(err.Error(), "sensitive directory") {
		t.Errorf("ValidateFilePath(%q) = %v, want an error containing %q", path, err, "sensitive directory")
	}
}
