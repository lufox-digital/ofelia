// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

//go:build windows

package config

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
)

// filePathPattern lists the characters a compose file path may contain once
// ValidateFilePath has turned its backslashes into forward slashes: those
// allowed on other systems, a leading drive letter such as C:/, and ~, which
// is part of 8.3 short names such as C:/Users/RUNNER~1, the form %TEMP% often
// takes.
const filePathPattern = `^(?:[a-zA-Z]:/[a-zA-Z0-9_\-\./~]*|[a-zA-Z0-9_\-\./~]+)$`

// isRemoteOrDevicePath reports a path on a network share (\\server\share)
// or in the device namespaces (\\.\, \\?\, \??\), in any mix of slashes.
// Reading a compose file from a share sends the user's NTLM credentials to
// its server. It must see the path before ValidateFilePath collapses "//"
// to "/".
func isRemoteOrDevicePath(path string) bool {
	volume := filepath.VolumeName(path)
	return strings.HasPrefix(filepath.ToSlash(path), "//") || (volume != "" && !isDriveLetter(volume))
}

// hasReservedDeviceName reports whether an element of a slash path is a
// reserved DOS device name, in any case and with any extension: CON, PRN,
// AUX, NUL, CONIN$, CONOUT$, and COM or LPT followed by a digit or by ¹, ²
// or ³. Opening such a path opens the device, in any directory. The list
// follows Go's filepath.IsLocal, plus COM0 and LPT0; a name with an
// extension is refused even where Windows 11 no longer opens the device.
func hasReservedDeviceName(path string) bool {
	// The volume goes first: in the drive-relative C:NUL, the element is NUL.
	path = path[len(filepath.VolumeName(path)):]
	for _, element := range strings.Split(path, "/") {
		if i := strings.IndexAny(element, ".:"); i >= 0 {
			element = element[:i]
		}
		if isReservedDeviceBaseName(strings.TrimRight(element, " ")) {
			return true
		}
	}
	return false
}

func isReservedDeviceBaseName(name string) bool {
	switch strings.ToUpper(name) {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	if len(name) < 4 {
		return false
	}
	switch strings.ToUpper(name[:3]) {
	case "COM", "LPT":
		switch name[3:] {
		case "0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "\u00b9", "\u00b2", "\u00b3":
			return true
		}
	}
	return false
}

func isDriveLetter(volume string) bool {
	return len(volume) == 2 && volume[1] == ':' &&
		(('a' <= volume[0] && volume[0] <= 'z') || ('A' <= volume[0] && volume[0] <= 'Z'))
}

// isSystemSensitivePath reports whether a path from cleanPath lies in the
// Windows directory or in Docker's data directory, on any drive and in any
// case. Windows drops trailing dots from a path element and accepts 8.3
// short names, so both forms are compared too.
func isSystemSensitivePath(path string) bool {
	key := comparablePath(path)
	for _, dir := range windowsSensitiveDirs() {
		if key == dir || strings.HasPrefix(key, dir+"/") {
			return true
		}
	}
	return false
}

// windowsSensitiveDirs returns the directories isSystemSensitivePath
// refuses, in the form comparablePath returns.
var windowsSensitiveDirs = sync.OnceValue(func() []string {
	systemRoot := envOr("SystemRoot", `C:\Windows`)
	dockerData := filepath.Join(envOr("ProgramData", `C:\ProgramData`), "docker")
	var dirs []string
	for _, dir := range []string{systemRoot, dockerData} {
		for _, form := range []string{dir, shortPath(dir)} {
			if key := comparablePath(filepath.ToSlash(form)); key != "" && key != "/" {
				dirs = append(dirs, key)
			}
		}
	}
	return dirs
})

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

// comparablePath drops the drive letter, the trailing dots of each element
// and the case: C:/Windows./System32 becomes /windows/system32.
func comparablePath(path string) string {
	path = cleanPath(path)
	elements := strings.Split(path, "/")
	for i, element := range elements {
		elements[i] = strings.ToLower(strings.TrimRight(element, "."))
	}
	return strings.Join(elements, "/")
}

// shortPath returns the 8.3 form of path. For a path that does not exist,
// the short form of its nearest existing parent is joined with the rest.
func shortPath(path string) string {
	if long, err := syscall.UTF16PtrFromString(path); err == nil {
		var buf [syscall.MAX_PATH]uint16
		if n, err := syscall.GetShortPathName(long, &buf[0], uint32(len(buf))); err == nil && int(n) < len(buf) {
			return syscall.UTF16ToString(buf[:n])
		}
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	return filepath.Join(shortPath(parent), filepath.Base(path))
}
