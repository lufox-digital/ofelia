// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

//go:build windows

package config

import (
	"os"
	pathpkg "path"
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

func isDriveLetter(volume string) bool {
	return len(volume) == 2 && volume[1] == ':' &&
		(('a' <= volume[0] && volume[0] <= 'z') || ('A' <= volume[0] && volume[0] <= 'Z'))
}

// isSystemSensitivePath reports whether a cleaned slash path lies in the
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
	path = pathpkg.Clean(path)
	if volume := filepath.VolumeName(path); isDriveLetter(volume) {
		path = path[len(volume):]
	}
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
