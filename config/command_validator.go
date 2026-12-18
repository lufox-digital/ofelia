// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package config

import (
	"fmt"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"strings"
)

// CommandValidator provides security validation for command arguments
type CommandValidator struct {
	// Allowed characters in Docker service names and file paths
	serviceNamePattern *regexp.Regexp
	filePathPattern    *regexp.Regexp
	// Dangerous patterns to block
	dangerousPatterns []*regexp.Regexp
}

// NewCommandValidator creates a new command validator with security rules
func NewCommandValidator() *CommandValidator {
	return &CommandValidator{
		// Docker service names: alphanumeric, underscore, hyphen, dot
		serviceNamePattern: regexp.MustCompile(`^[a-zA-Z0-9_\-\.]+$`),
		filePathPattern:    regexp.MustCompile(filePathPattern),
		// Patterns that could indicate command injection attempts
		dangerousPatterns: []*regexp.Regexp{
			regexp.MustCompile(`\$\(`),       // Command substitution $(...)
			regexp.MustCompile("`"),          // Backtick command substitution
			regexp.MustCompile(`\|`),         // Pipe to command
			regexp.MustCompile(`;`),          // Command separator
			regexp.MustCompile(`&{1,2}`),     // Background or AND operator
			regexp.MustCompile(`>`),          // Redirect output
			regexp.MustCompile(`<`),          // Redirect input
			regexp.MustCompile(`\.\./\.\./`), // Directory traversal attempts
			regexp.MustCompile(`\x00`),       // Null byte injection
		},
	}
}

// ValidateServiceName validates a Docker service name for safety
func (v *CommandValidator) ValidateServiceName(service string) error {
	if service == "" {
		return fmt.Errorf("service name cannot be empty")
	}

	if len(service) > 255 {
		return fmt.Errorf("service name too long (max 255 characters)")
	}

	// Check for dangerous patterns first (before character validation)
	for _, pattern := range v.dangerousPatterns {
		if pattern.MatchString(service) {
			return fmt.Errorf("service name contains dangerous pattern: %s", service)
		}
	}

	// Then check for valid characters
	if !v.serviceNamePattern.MatchString(service) {
		return fmt.Errorf("service name contains invalid characters: %s", service)
	}

	return nil
}

// ValidateFilePath validates a Docker compose file path for safety
func (v *CommandValidator) ValidateFilePath(path string) error {
	if path == "" {
		return fmt.Errorf("file path cannot be empty")
	}

	if len(path) > 4096 {
		return fmt.Errorf("file path too long (max 4096 characters)")
	}

	if err := v.ValidateLocalPath(path); err != nil {
		return err
	}

	// Normalize path to prevent tricks. On Windows a backslash separates
	// path elements too, so the checks below see it as a forward slash.
	path = strings.ReplaceAll(filepath.ToSlash(path), "//", "/")

	// Check for dangerous patterns first (before character validation)
	for _, pattern := range v.dangerousPatterns {
		if pattern.MatchString(path) {
			return fmt.Errorf("file path contains dangerous pattern: %s", path)
		}
	}
	// The traversal pattern also applies once "." and ".." are resolved:
	// ".././../etc" climbs two levels like "../../etc". One leading ".."
	// stays allowed.
	cleaned := cleanPath(path)
	if strings.HasPrefix(cleaned+"/", "../../") {
		return fmt.Errorf("file path contains dangerous pattern: %s", path)
	}
	if isSensitivePath(path, cleaned) {
		return fmt.Errorf("file path attempts to access sensitive directory: %s", path)
	}

	// Then check for valid characters
	if !v.filePathPattern.MatchString(path) {
		return fmt.Errorf("file path contains invalid characters: %s", path)
	}

	return nil
}

// ValidateLocalPath refuses only a path that leaves the local file system
// or opens a device: on Windows a network share or device namespace, or a
// reserved device name such as NUL in any element. It is the check for a
// path that is opened before ValidateFilePath applies.
func (v *CommandValidator) ValidateLocalPath(path string) error {
	// A share path also sends the user's credentials to the share's server.
	if isRemoteOrDevicePath(path) {
		return fmt.Errorf("file path names a network share or device: %s", path)
	}
	if hasReservedDeviceName(filepath.ToSlash(path)) {
		return fmt.Errorf("file path names a reserved device: %s", path)
	}
	return nil
}

// cleanPath resolves the "." and ".." elements of a slash path after
// dropping its drive letter. Windows keeps ".." above a root at the root,
// so C:/../Windows is C:/Windows and cleans to /Windows, not Windows.
func cleanPath(path string) string {
	return pathpkg.Clean(path[len(filepath.VolumeName(path)):])
}

// isSensitivePath reports whether a slash-separated path, or its form
// from cleanPath, lies in a system directory: "/srv/app/.././../etc/passwd"
// is caught like "/etc/passwd". A relative path with ".." stays allowed;
// only where it leads is checked. The Unix directories apply only to a
// path without a volume name, so C:/dev/shop is not /dev, and the Windows
// directories only to a rooted path, so ../Windows/build is not C:/Windows.
func isSensitivePath(path, cleaned string) bool {
	volume := filepath.VolumeName(path)
	if volume == "" {
		for _, prefix := range []string{"/etc/", "/proc/", "/sys/", "/dev/"} {
			if strings.HasPrefix(path, prefix) || strings.HasPrefix(cleaned+"/", prefix) {
				return true
			}
		}
	}
	rooted := volume != "" || strings.HasPrefix(path, "/")
	return rooted && isSystemSensitivePath(cleaned)
}

// ValidateCommandArgs validates command arguments for safety
func (v *CommandValidator) ValidateCommandArgs(args []string) error {
	for i, arg := range args {
		if len(arg) > 4096 {
			return fmt.Errorf("argument %d too long (max 4096 characters)", i)
		}

		for _, pattern := range v.dangerousPatterns {
			if pattern.MatchString(arg) {
				return fmt.Errorf("argument %d contains dangerous pattern: %s", i, arg)
			}
		}

		// Check for null bytes
		if strings.Contains(arg, "\x00") {
			return fmt.Errorf("argument %d contains null byte", i)
		}
	}

	return nil
}

// SanitizeCommand removes potentially dangerous characters from a command string
func (v *CommandValidator) SanitizeCommand(cmd string) string {
	// Remove null bytes
	cmd = strings.ReplaceAll(cmd, "\x00", "")

	// Limit length
	if len(cmd) > 4096 {
		cmd = cmd[:4096]
	}

	return cmd
}
