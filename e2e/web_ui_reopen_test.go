//go:build e2e && unix

// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package e2e

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestE2E_WebUI_ReopenDuringUpdate covers a job reopened for editing while
// its own update is in flight (#1015). The Edit button fills the form from
// the job list, which still holds the values from before the update:
//
//   - when the user has not touched the reopened form, the late success
//     fills it with the saved values, so the next submit does not revert
//     the update;
//   - when the user has typed into it, the input stays, and the success
//     says that the form holds values from before the update.
//
// The update is held in the page by wrapping fetch, as in
// TestE2E_WebUI_Feedback.
func TestE2E_WebUI_ReopenDuringUpdate(t *testing.T) {
	t.Parallel()

	browserPath := chromeExecutable()
	if browserPath == "" {
		t.Skip("no Chrome/Chromium executable found; skipping browser-driven UI test")
	}

	addr := reserveLoopbackAddr(t)
	configPath := writeConfig(t, `[global]
  log-level = info

[job-local "e2e-reopen-seed"]
  schedule = @hourly
  command = echo seed
`)
	daemon := startDaemon(t, configPath, "--enable-web", "--web-address="+addr)
	t.Cleanup(func() { daemon.shutdown(t, 15*time.Second) })

	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(),
		append(chromedp.DefaultExecAllocatorOptions[:], chromedp.ExecPath(browserPath))...)
	t.Cleanup(cancelAlloc)
	browserCtx, cancelBrowser := chromedp.NewContext(allocCtx)
	t.Cleanup(cancelBrowser)
	ctx, cancelTimeout := context.WithTimeout(browserCtx, 90*time.Second)
	t.Cleanup(cancelTimeout)

	const job = "e2e-reopen"
	editBtn := fmt.Sprintf(`#jobs tbody button[data-action="edit"][data-job=%q]`, job)
	read := func(what, expr string) string {
		t.Helper()
		got, err := chromedp.Run(ctx, chromedp.Evaluate[string](expr))
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		return got
	}
	// waitFor polls expr until it returns want, and returns its last value.
	waitFor := func(what, expr, want string) string {
		t.Helper()
		var got string
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if got = read(what, expr); got == want {
				break
			}
		}
		return got
	}
	// setField sets a field the way typing does: the value and an input event.
	setField := func(id, value string) {
		t.Helper()
		js := fmt.Sprintf(`(() => { const i = document.getElementById(%q); i.value = %q;
			i.dispatchEvent(new Event('input', {bubbles: true})); })()`, id, value)
		if _, err := chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](js)); err != nil {
			t.Fatalf("set %s: %v", id, err)
		}
	}
	// The next request to /api/jobs/ waits for window.__release(); its
	// answer has been handled once window.__jobReq.done is true.
	const hold = `(() => { const f = (window.__fetch ??= window.fetch); window.__jobReq = {n: 0, done: false};
		window.fetch = async (u, o) => {
			if (window.__failDash && String(u).includes('/api/dashboard')) return new Response('', {status: 503});
			if (!String(u).startsWith('/api/jobs/') || window.__jobReq.n++) return f(u, o);
			try { await new Promise(r => { window.__release = r; }); return await f(u, o); }
			finally { setTimeout(() => { window.__jobReq.done = true; }, 100); }
		}; })()`
	const command = `document.getElementById('jobCommand').value`
	// An update of the job to cmd, held in flight while the user goes to the
	// Jobs tab and opens the same job for editing again.
	updateAndReopen := func(cmd string) {
		t.Helper()
		err := chromedp.Do(ctx,
			chromedp.Click(chromedp.CSS(`#btn-jobs`)),
			chromedp.Click(chromedp.CSS(editBtn)),
			chromedp.WaitVisible(chromedp.CSS(`#jobCommand`)),
		)
		if err != nil {
			t.Fatalf("open the job: %v", err)
		}
		setField("jobCommand", cmd)
		if _, err = chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](hold)); err != nil {
			t.Fatalf("hold the update: %v", err)
		}
		err = chromedp.Do(ctx,
			chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
			chromedp.Click(chromedp.CSS(`#btn-jobs`)),
			chromedp.Click(chromedp.CSS(editBtn)),
			chromedp.WaitVisible(chromedp.CSS(`#jobCommand`)),
		)
		if err != nil {
			t.Fatalf("submit and reopen the job: %v", err)
		}
	}
	release := func() {
		t.Helper()
		if _, err := chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](`window.__release()`)); err != nil {
			t.Fatalf("answer the held update: %v", err)
		}
		if waitFor("wait for the update", `String(window.__jobReq.done)`, "true") != "true" {
			t.Fatal("the held update did not finish within 10s")
		}
	}

	err := chromedp.Do(ctx,
		chromedp.Navigate("http://"+addr+"/"),
		chromedp.WaitVisible(chromedp.CSS(`#jobs tbody button.job-name`)),
		chromedp.Click(chromedp.CSS(`#btn-form`)),
		chromedp.SendKeys(chromedp.CSS(`#jobName`), job),
		chromedp.SendKeys(chromedp.CSS(`#jobSchedule`), "@hourly"),
		chromedp.SendKeys(chromedp.CSS(`#jobCommand`), "echo one"),
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		chromedp.WaitVisible(chromedp.CSS(editBtn)),
	)
	if err != nil {
		t.Fatalf("create the job: %v", err)
	}
	// A second job, updated while the first one's update is not yet in the
	// job list.
	const second = job + "-second"
	secondEdit := fmt.Sprintf(`#jobs tbody button[data-action="edit"][data-job=%q]`, second)
	err = chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`#btn-form`)),
		chromedp.SendKeys(chromedp.CSS(`#jobName`), second),
		chromedp.SendKeys(chromedp.CSS(`#jobSchedule`), "@hourly"),
		chromedp.SendKeys(chromedp.CSS(`#jobCommand`), "echo second"),
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		chromedp.WaitVisible(chromedp.CSS(secondEdit)),
	)
	if err != nil {
		t.Fatalf("create the second job: %v", err)
	}

	// Reopened and left alone: the form follows the update.
	updateAndReopen("echo two")
	if got := read("read the reopened form", command); got != "echo one" {
		t.Fatalf("reopened form before the update has finished: command = %q, want %q (the job list's value)", got, "echo one")
	}
	release()
	got := waitFor("read the form after the update",
		`[`+command+`, String(editing), document.getElementById('formSubmitBtn').textContent.trim()].join('|')`,
		"echo two|"+job+"|Update Job")
	if got != "echo two|"+job+"|Update Job" {
		t.Errorf("reopened, untouched form after the update: command|editing|button = %q, want the saved command, still editing the job", got)
	}
	// Its next submit keeps the update: the daemon still has the command.
	if _, err = chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](hold)); err != nil {
		t.Fatalf("hold the submit: %v", err)
	}
	if _, err = chromedp.Run(ctx, chromedp.Click(chromedp.CSS(`#formSubmitBtn`))); err != nil {
		t.Fatalf("submit the reloaded form: %v", err)
	}
	release()
	stored := fmt.Sprintf(`(() => { window.__stored = ''; fetch(dashboardURL()).then(r => r.json()).then(d => {
		window.__stored = [...d.jobs, ...d.disabled].find(j => j.name === %q)?.command ?? 'missing'; }); })()`, job)
	if _, err = chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](stored)); err != nil {
		t.Fatalf("ask the daemon: %v", err)
	}
	if got = waitFor("read the stored command", `window.__stored`, "echo two"); got != "echo two" {
		t.Errorf("command the daemon has after submitting the reopened form = %q, want %q", got, "echo two")
	}

	// Reopened and typed into: the input stays, and the success says the
	// form holds values from before the update.
	updateAndReopen("echo three")
	setField("jobSchedule", "@daily")
	// The job list stays from before the update: every dashboard request
	// fails until the notice has been followed.
	if _, err = chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](`window.__failDash = true`)); err != nil {
		t.Fatalf("fail the dashboard: %v", err)
	}
	release()
	want := `Job "` + job + `" updated. The form still shows its values from before this update`
	got = waitFor("read the feedback",
		`(document.querySelector('#notice.visible')?.textContent ?? '').slice(0, `+fmt.Sprint(len(want))+`)`, want)
	if got != want {
		t.Errorf("toast after an update whose reopened form was changed = %q, want it to start with %q", got, want)
	}
	got = read("read the form", `[document.getElementById('jobSchedule').value, `+command+`].join('|')`)
	if got != "@daily|echo two" {
		t.Errorf("reopened, changed form after the update: schedule|command = %q, want the user's form kept as %q", got, "@daily|echo two")
	}
	if strings.Contains(got, "echo three") {
		t.Errorf("the user's form was overwritten: %q", got)
	}

	// Doing what the notice says takes it away, and the form shows the
	// saved values, also while the job list is still from before the update.
	err = chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`#btn-jobs`)),
		chromedp.Click(chromedp.CSS(editBtn)),
		chromedp.WaitVisible(chromedp.CSS(`#jobCommand`)),
	)
	if err != nil {
		t.Fatalf("open the job again: %v", err)
	}
	got = read("read the form and the notice", `[`+command+`, document.querySelector('#notice.visible')?.textContent ?? ''].join('|')`)
	if got != "echo three|" {
		t.Errorf("job opened again after the notice, job list stale: command|notice = %q, want the saved command and no notice", got)
	}
	// Saves of other jobs meanwhile (an update and a create) do not take
	// the first job's saved values away.
	err = chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`#btn-jobs`)),
		chromedp.Click(chromedp.CSS(secondEdit)),
		chromedp.WaitVisible(chromedp.CSS(`#jobCommand`)),
	)
	if err != nil {
		t.Fatalf("open the second job: %v", err)
	}
	setField("jobCommand", "echo second again")
	err = chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		chromedp.WaitVisible(chromedp.CSS(`#btn-jobs[aria-selected="true"]`)),
		chromedp.Click(chromedp.CSS(`#btn-form`)),
		chromedp.SendKeys(chromedp.CSS(`#jobName`), job+"-third"),
		chromedp.SendKeys(chromedp.CSS(`#jobSchedule`), "@hourly"),
		chromedp.SendKeys(chromedp.CSS(`#jobCommand`), "echo third"),
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		chromedp.WaitVisible(chromedp.CSS(`#btn-jobs[aria-selected="true"]`)),
		chromedp.Click(chromedp.CSS(editBtn)),
		chromedp.WaitVisible(chromedp.CSS(`#jobCommand`)),
	)
	if err != nil {
		t.Fatalf("update and create other jobs, then open the job: %v", err)
	}
	if got = read("read the form", command); got != "echo three" {
		t.Errorf("job opened after saves of other jobs, job list stale: command = %q, want the saved %q", got, "echo three")
	}
	if _, err = chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](`window.__failDash = false`)); err != nil {
		t.Fatalf("answer the dashboard again: %v", err)
	}

	// Clear takes the notice away too: the form it describes is gone.
	updateAndReopen("echo three again")
	setField("jobSchedule", "@daily")
	release()
	if got = waitFor("wait for the notice", `String(!!document.querySelector('#notice.visible.error'))`, "true"); got != "true" {
		t.Fatal("no notice after an update whose reopened form was changed")
	}
	if _, err = chromedp.Run(ctx, chromedp.Click(chromedp.CSS(`#formClearBtn`))); err != nil {
		t.Fatalf("clear the form: %v", err)
	}
	if got = read("read the notice", `document.querySelector('#notice.visible')?.textContent ?? ''`); got != "" {
		t.Errorf("notice after Clear = %q, want none", got)
	}

	// Reopened, then cleared: the form creates a new job, so the update
	// has nothing to say about it.
	updateAndReopen("echo five")
	if _, err = chromedp.Run(ctx, chromedp.Click(chromedp.CSS(`#formClearBtn`))); err != nil {
		t.Fatalf("clear the form: %v", err)
	}
	release()
	want = `Job "` + job + `" updated.`
	// The toast's text ends with its (hidden) Dismiss button.
	toastText := `(document.querySelector('#notice.visible')?.textContent ?? '').replace(/Dismiss$/, '')`
	got = waitFor("read the feedback", toastText, want)
	if got != want {
		t.Errorf("toast after an update whose reopened form was cleared = %q, want %q", got, want)
	}
	if got = read("read the form", `[document.getElementById('jobName').value, `+command+`].join('|')`); got != "|" {
		t.Errorf("cleared form after the update: name|command = %q, want it left empty", got)
	}

	// Reopened, cleared, and the job's name typed into the new form: that
	// form was never filled from the job list either.
	err = chromedp.Do(ctx,
		chromedp.WaitNotPresent(chromedp.CSS(`#notice.visible`)), // the last toast has faded
	)
	if err != nil {
		t.Fatalf("wait for the toast to fade: %v", err)
	}
	updateAndReopen("echo six")
	if _, err = chromedp.Run(ctx, chromedp.Click(chromedp.CSS(`#formClearBtn`))); err != nil {
		t.Fatalf("clear the form: %v", err)
	}
	setField("jobName", job)
	release()
	got = waitFor("read the feedback", toastText, want)
	if got != want {
		t.Errorf("toast after an update whose reopened form was cleared and given the job's name = %q, want %q", got, want)
	}

	// Not reopened: typing on in the submitted form gets no such warning,
	// since the form never held the job list's values.
	err = chromedp.Do(ctx,
		chromedp.WaitNotPresent(chromedp.CSS(`#notice.visible`)), // the last toast has faded
		chromedp.Click(chromedp.CSS(`#btn-jobs`)),
		chromedp.Click(chromedp.CSS(editBtn)),
		chromedp.WaitVisible(chromedp.CSS(`#jobCommand`)),
	)
	if err != nil {
		t.Fatalf("open the job: %v", err)
	}
	setField("jobCommand", "echo four")
	if _, err = chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](hold)); err != nil {
		t.Fatalf("hold the update: %v", err)
	}
	if _, err = chromedp.Run(ctx, chromedp.Click(chromedp.CSS(`#formSubmitBtn`))); err != nil {
		t.Fatalf("submit: %v", err)
	}
	setField("jobSchedule", "@weekly")
	release()
	got = waitFor("read the feedback", toastText, want)
	if got != want {
		t.Errorf("toast after an update whose form was changed but not reopened = %q, want %q", got, want)
	}

	// Once the job list is from after the update, Edit takes the job from
	// it again: here another tab has changed the job since.
	other := fmt.Sprintf(`apiPost('/api/jobs/update', {name: %q, type: 'local', schedule: '@hourly', command: 'echo other tab',
		image: '', container: '', file: '', service: '', exec: false, user: ''})`, job)
	if _, err = chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](other)); err != nil {
		t.Fatalf("update the job from another tab: %v", err)
	}
	if got = waitFor("wait for the job list", `jobByName(`+fmt.Sprintf("%q", job)+`)?.command ?? ''`, "echo other tab"); got != "echo other tab" {
		t.Fatalf("job list after the other tab's update: command = %q, want %q", got, "echo other tab")
	}
	err = chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`#btn-jobs`)),
		chromedp.Click(chromedp.CSS(editBtn)),
		chromedp.WaitVisible(chromedp.CSS(`#jobCommand`)),
	)
	if err != nil {
		t.Fatalf("open the job: %v", err)
	}
	if got = read("read the form", command); got != "echo other tab" {
		t.Errorf("job opened once the list is current: command = %q, want the list's %q", got, "echo other tab")
	}
}
