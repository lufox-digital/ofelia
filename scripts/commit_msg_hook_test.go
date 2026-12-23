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
	"gopkg.in/yaml.v3"
)

const signOff = "Signed-off-by: Jane Doe <jane@example.com>\n"

// commitMsgHook returns the script of a commit-msg command in lefthook.yml.
func commitMsgHook(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "lefthook.yml"))
	require.NoError(t, err)
	var config map[string]yaml.Node
	require.NoError(t, yaml.Unmarshal(data, &config))
	var hook struct {
		Commands map[string]struct {
			Run string
		}
	}
	commitMsg := config["commit-msg"]
	require.NoError(t, commitMsg.Decode(&hook))
	script := hook.Commands[name].Run
	require.Contains(t, script, "{1}", "commit-msg command %q", name)
	return script
}

// runCommitMsgHook runs a commit-msg command the way lefthook does: {1} is
// replaced by the path of the message file and the script is given to the
// shell. It runs on the branch main, where the hook is strictest.
func runCommitMsgHook(t *testing.T, shell, name, message string) (string, error) {
	t.Helper()
	repo := t.TempDir()
	git := exec.Command("git", "init", "--quiet", "--initial-branch=main", repo)
	require.NoError(t, git.Run())
	commit := exec.Command("git", "-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com",
		"-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", "commit", "--quiet", "--allow-empty", "-m", "init")
	out, err := commit.CombinedOutput()
	require.NoError(t, err, string(out))
	require.NoError(t, os.WriteFile(filepath.Join(repo, "MSG"), []byte(message), 0o600))

	cmd := exec.Command(shell, "-c", strings.ReplaceAll(commitMsgHook(t, name), "{1}", "MSG"))
	cmd.Dir = repo
	out, err = cmd.CombinedOutput()
	return string(out), err
}

// The echo of dash, the sh of Debian and Ubuntu, interprets backslash escapes
// and the echo of bash does not. A hook must read a message with a backslash
// the same way under both.
func TestCommitMsgHooks_BackslashesInTheMessage(t *testing.T) {
	t.Parallel()
	for _, shell := range []string{"dash", "bash", "sh"} {
		if _, err := exec.LookPath(shell); err != nil {
			t.Logf("%s is not installed", shell)
			continue
		}
		for _, tc := range []struct {
			name, hook, message string
			fails               bool
			want, unwanted      string
		}{
			{
				name: "sign-off after a backslash-c", hook: "dco-signoff",
				message: "fix: read the file\n\nThe path is C:\\srv\\compose.yaml.\n\n" + signOff,
			},
			{
				name: "no sign-off", hook: "dco-signoff",
				message: "fix: read the file\n\nThe path is C:\\srv\\compose.yaml.\n",
				fails:   true, want: "Missing DCO sign-off",
			},
			{
				name: "a backslash-n before Merge makes no merge commit", hook: "dco-signoff",
				message: "fix: read C:\\nMerge\n",
				fails:   true, want: "Missing DCO sign-off",
			},
			{
				name: "a backslash-n starts no sign-off line", hook: "dco-signoff",
				message: "fix: explain \\nSigned-off-by: Jane Doe <jane@example.com>\n",
				fails:   true, want: "Missing DCO sign-off",
			},
			{
				name: "merge commit", hook: "dco-signoff",
				message: "Merge branch 'a' into b\n",
			},
			{
				name: "a backslash-n before Merge makes no merge commit", hook: "message-format",
				message: "fix: read C:\\nMerge\n",
				want:    "Commit message format validated", unwanted: "skipping validation",
			},
			{
				name: "a backslash-n before wip makes no WIP commit", hook: "message-format",
				message: "fix: read C:\\nwip\n",
				want:    "Commit message format validated",
			},
			{
				name: "a WIP commit on main", hook: "message-format",
				message: "wip: something\n",
				fails:   true, want: "not allowed on main/master",
			},
			{
				name: "the shown message is complete", hook: "message-format",
				message: "read C:\\srv\\compose.yaml again\n",
				want:    "Your message: read C:\\srv\\compose.yaml again\n",
			},
			{
				name: "merge commit", hook: "message-format",
				message: "Merge branch 'a' into b\n", want: "skipping validation",
			},
		} {
			t.Run(shell+"/"+tc.hook+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				out, err := runCommitMsgHook(t, shell, tc.hook, tc.message)
				if tc.fails {
					require.Error(t, err, out)
				} else {
					require.NoError(t, err, out)
				}
				assert.Contains(t, out, tc.want)
				if tc.unwanted != "" {
					assert.NotContains(t, out, tc.unwanted)
				}
			})
		}
	}
}
