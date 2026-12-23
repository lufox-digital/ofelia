// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ghStub answers the calls of update-release-notes.sh for one release and
// stores the notes that the script publishes.
const ghStub = `#!/bin/sh
case "$1 $2" in
"release list") echo v0.7.0 ;;
"release view") cat "$STUB_DIR/notes" ;;
"release edit") cat "$7" > "$STUB_DIR/published" ;;
*) echo 1 ;;
esac
`

// The script appends a section to notes that people wrote. A backslash in
// them is text, not an escape sequence.
func TestUpdateReleaseNotes_KeepsBackslashesInTheNotes(t *testing.T) {
	t.Parallel()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	const notes = "Paths such as C:\\new\\compose.yaml load.\n\nLast line."
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "gh"), []byte(ghStub), 0o700)) //nolint:gosec // the stub must be executable
	require.NoError(t, os.WriteFile(filepath.Join(dir, "notes"), []byte(notes), 0o600))

	cmd := exec.Command(bash, "update-release-notes.sh")
	cmd.Env = append(os.Environ(), "STUB_DIR="+dir, "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	cmd.Stdin = strings.NewReader("yes\n")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))

	published, err := os.ReadFile(filepath.Join(dir, "published"))
	require.NoError(t, err, string(out))
	assert.True(t, strings.HasPrefix(string(published), notes+"\n---\n\n## Included in this release\n\n["), "%s", published)
}
