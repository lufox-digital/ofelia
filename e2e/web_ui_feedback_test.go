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

// TestE2E_WebUI_Feedback drives the real web UI through the feedback paths
// a markup assertion cannot see:
//
//   - a schedule the parser refuses is reported at the Schedule field
//     (aria-invalid, focus, the parser's reason), not only in a toast;
//   - a valid save is confirmed and its row is marked;
//   - Delete asks in the page's dialog with Cancel focused, and Escape
//     keeps the job;
//   - the formatter for the Config tab prints durations the way Go does.
func TestE2E_WebUI_Feedback(t *testing.T) {
	t.Parallel()

	browserPath := chromeExecutable()
	if browserPath == "" {
		t.Skip("no Chrome/Chromium executable found; skipping browser-driven UI test")
	}

	addr := reserveLoopbackAddr(t)
	configPath := writeConfig(t, `[global]
  log-level = info

[job-local "e2e-web-feedback-seed"]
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

	const job = "e2e-web-feedback"
	read := func(what, expr string) string {
		t.Helper()
		got, err := chromedp.Run(ctx, chromedp.Evaluate[string](expr))
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		return got
	}
	// The next request to /api/jobs/ goes through wrap, an async function
	// body over (u, o, f) that must return the response; done reports when
	// it has finished.
	stubNextJobRequest := func(t *testing.T, wrap string) {
		t.Helper()
		js := fmt.Sprintf(`(() => { const f = (window.__fetch ??= window.fetch); window.__jobReq = {n: 0, done: false};
			window.fetch = async (u, o) => {
				if (!String(u).startsWith('/api/jobs/')) return f(u, o);
				if (window.__jobReq.n++) return f(u, o);
				try { return await (async (u, o, f) => { %s })(u, o, f); }
				finally { setTimeout(() => { window.__jobReq.done = true; }, 100); }
			}; })()`, wrap)
		if _, err := chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](js)); err != nil {
			t.Fatalf("stub the job request: %v", err)
		}
	}
	waitJobRequest := func(t *testing.T) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if read("wait for the job request", `String(window.__jobReq.done)`) == "true" {
				return
			}
		}
		t.Fatal("the job request did not finish within 10s")
	}
	center := func(sel string) (float64, float64) {
		t.Helper()
		var xy []float64
		js := fmt.Sprintf(`(() => { const e = document.querySelector(%q); e.scrollIntoView({block: 'center'});
			const r = e.getBoundingClientRect(); return [r.x + r.width / 2, r.y + r.height / 2]; })()`, sel)
		xy, err := chromedp.Run(ctx, chromedp.Evaluate[[]float64](js))
		if err != nil || len(xy) != 2 {
			t.Fatalf("locate %s: %v", sel, err)
		}
		return xy[0], xy[1]
	}

	err := chromedp.Do(ctx,
		chromedp.Navigate("http://"+addr+"/"),
		chromedp.WaitVisible(chromedp.CSS(`#jobs tbody button.job-name`)),
		chromedp.Click(chromedp.CSS(`#btn-form`)),
		chromedp.SendKeys(chromedp.CSS(`#jobName`), job),
		chromedp.SendKeys(chromedp.CSS(`#jobSchedule`), "every tuesday"),
		chromedp.SendKeys(chromedp.CSS(`#jobCommand`), "echo hi"),
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		chromedp.WaitVisible(chromedp.CSS(`#jobScheduleError`)),
	)
	if err != nil {
		t.Fatalf("submit a bad schedule: %v", err)
	}
	got := read("read the field error", `[document.activeElement.id,
		document.getElementById('jobSchedule').getAttribute('aria-invalid'),
		document.getElementById('jobScheduleError').textContent].join('|')`)
	if !strings.HasPrefix(got, "jobSchedule|true|invalid schedule: ") {
		t.Fatalf("after a refused schedule: focus|aria-invalid|message = %q, want the Schedule field marked and focused with the parser's reason", got)
	}

	// Editing the marked field clears its error (the input event).
	got = read("correct the schedule", `(() => { const i = document.getElementById('jobSchedule');
		i.value = '@hourly'; i.dispatchEvent(new Event('input'));
		return String(i.hasAttribute('aria-invalid')); })()`)
	if got != "false" {
		t.Fatal("editing the schedule left it marked invalid")
	}

	if _, err = chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](`(() => { const i = document.getElementById('jobSchedule');
		i.value = 'every tuesday'; i.dispatchEvent(new Event('input')); })()`)); err != nil {
		t.Fatalf("set the schedule: %v", err)
	}
	// An error toast from somewhere else (a row action) stays: the field
	// error is no answer to it.
	if _, err = chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](`toast.error('Job "other" could not be started.')`)); err != nil {
		t.Fatalf("show an unrelated error: %v", err)
	}
	// The submit clears the field error; the refusal shows it again.
	err = chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		chromedp.WaitVisible(chromedp.CSS(`#jobScheduleError`)),
	)
	if err != nil {
		t.Fatalf("submit the bad schedule again: %v", err)
	}
	if got = read("read the toast", `document.querySelector('#notice.visible')?.textContent ?? ''`); !strings.HasPrefix(got, `Job "other" could not be started.`) {
		t.Errorf("toast after a field error = %q, want the unrelated error kept", got)
	}

	// The user leaves the form while the request is in flight: the refusal
	// comes as a toast, not as an error in a form nobody sees.
	stubNextJobRequest(t, `await new Promise(r => { window.__release = r; }); return f(u, o);`)
	err = chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		chromedp.Click(chromedp.CSS(`#btn-jobs`)),
	)
	if err != nil {
		t.Fatalf("submit and leave the form: %v", err)
	}
	if _, err = chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](`window.__release()`)); err != nil {
		t.Fatalf("answer the held request: %v", err)
	}
	waitJobRequest(t)
	// The app reads the body after the request has finished: wait for the
	// toast, bounded.
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		got = read("read the feedback", `[document.querySelector('#notice.visible')?.textContent ?? '',
			String(document.getElementById('jobSchedule').hasAttribute('aria-invalid'))].join('|')`)
		if strings.Contains(got, "was not created: invalid schedule: ") {
			break
		}
	}
	if !strings.HasPrefix(got, `Job "`+job+`" was not created: invalid schedule: `) || !strings.HasSuffix(got, "|false") {
		t.Errorf("after leaving the form: toast|field marked = %q, want the reason in a toast and the field unmarked", got)
	}
	// Dismissed, as a user would: the error toast stays until then, over
	// the bottom-right corner where the submit button is.
	err = chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`#notice .notice-close`)),
		chromedp.Click(chromedp.CSS(`#btn-form`)),
	)
	if err != nil {
		t.Fatalf("back to the form: %v", err)
	}
	if _, err = chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](`(() => { const i = document.getElementById('jobSchedule');
		i.value = '@hourly'; i.dispatchEvent(new Event('input')); })()`)); err != nil {
		t.Fatalf("set the schedule: %v", err)
	}
	err = chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		chromedp.WaitVisible(chromedp.CSS(`#jobs tbody tr.just-saved`)),
		// The toast fills its live region 50 ms after it clears it, so a
		// repeated message is announced again.
		chromedp.Sleep(300*time.Millisecond),
	)
	if err != nil {
		t.Fatalf("save a valid job: %v", err)
	}
	got = read("read the save feedback", `document.querySelector('#jobs tbody tr.just-saved').dataset.jobName + '|' +
		document.getElementById('liveStatus').textContent`)
	if want := job + `|Job "` + job + `" created.`; got != want {
		t.Fatalf("after a save: marked row|announcement = %q, want %q", got, want)
	}

	del := fmt.Sprintf(`#jobs tbody button[data-action="delete"][data-job=%q]`, job)
	err = chromedp.Do(ctx,
		chromedp.Focus(chromedp.CSS(del)),
		chromedp.KeyEvent("\r"),
		chromedp.WaitVisible(chromedp.CSS(`#confirmDialog[open]`)),
	)
	if err != nil {
		t.Fatalf("open the delete confirmation: %v", err)
	}
	if got = read("read the focus in the dialog", `document.activeElement.id`); got != "confirmCancel" {
		t.Fatalf("focus in the delete confirmation = %q, want confirmCancel", got)
	}
	err = chromedp.Do(ctx,
		chromedp.KeyEvent("\x1b"), // Escape
		chromedp.WaitNotPresent(chromedp.CSS(`#confirmDialog[open]`)),
		chromedp.Sleep(uiRefreshInterval+time.Second),
	)
	if err != nil {
		t.Fatalf("cancel the delete: %v", err)
	}
	if got = read("look for the job", fmt.Sprintf(`String(!!document.querySelector('#jobs tbody tr[data-job-name=%q]'))`, job)); got != "true" {
		t.Fatal("Escape in the delete confirmation deleted the job")
	}

	// A double click on Delete opens the dialog and leaves it open; so does
	// a text selection dragged out of the dialog onto the backdrop.
	dx, dy := center(del)
	err = chromedp.Do(ctx,
		chromedp.MouseClickXY(dx, dy),
		chromedp.MouseClickXY(dx, dy, chromedp.ClickCount(2)),
		chromedp.Sleep(200*time.Millisecond),
	)
	if err != nil {
		t.Fatalf("double-click Delete: %v", err)
	}
	if got = read("read the dialog", `String(document.getElementById('confirmDialog').open)`); got != "true" {
		t.Error("a double click on Delete closed the confirmation at once")
	}
	got = read("open the dialog", `(() => { const d = document.getElementById('confirmDialog'); if (!d.open) d.showModal();
		const r = document.getElementById('confirmText').getBoundingClientRect(); return [r.x + 2, r.y + r.height / 2, 5, 5].join(','); })()`)
	var tx, ty float64
	if _, err = fmt.Sscanf(got, "%f,%f,", &tx, &ty); err != nil {
		t.Fatalf("locate the dialog text %q: %v", got, err)
	}
	err = chromedp.Do(ctx,
		chromedp.MouseEvent(chromedp.MousePressed, tx, ty, chromedp.ButtonLeft, chromedp.ClickCount(1)),
		chromedp.MouseEvent(chromedp.MouseMoved, 5, 5, chromedp.ButtonLeft),
		chromedp.MouseEvent(chromedp.MouseReleased, 5, 5, chromedp.ButtonLeft, chromedp.ClickCount(1)),
		chromedp.Sleep(200*time.Millisecond),
	)
	if err != nil {
		t.Fatalf("drag out of the dialog: %v", err)
	}
	if got = read("read the dialog", `String(document.getElementById('confirmDialog').open)`); got != "true" {
		t.Error("a selection dragged onto the backdrop closed the confirmation")
	}
	err = chromedp.Do(ctx,
		chromedp.KeyEvent("\x1b"),
		chromedp.WaitNotPresent(chromedp.CSS(`#confirmDialog[open]`)),
	)
	if err != nil {
		t.Fatalf("close the confirmation: %v", err)
	}

	// The poll may rebuild the rows while the dialog is open: closing it
	// puts focus on the rebuilt Delete button, not on <body>.
	err = chromedp.Do(ctx,
		chromedp.Focus(chromedp.CSS(del)),
		chromedp.KeyEvent("\r"),
		chromedp.WaitVisible(chromedp.CSS(`#confirmDialog[open]`)),
		chromedp.Evaluate[chromedp.Void](`(() => { const tb = document.querySelector('#jobs tbody');
			tb.replaceChildren(...Array.from(tb.rows, r => r.cloneNode(true))); })()`),
		chromedp.KeyEvent("\x1b"),
		chromedp.WaitNotPresent(chromedp.CSS(`#confirmDialog[open]`)),
	)
	if err != nil {
		t.Fatalf("cancel the delete after a rebuild: %v", err)
	}
	// The close event, which puts focus back, is a task queued by close().
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if got = read("read the focus", `document.activeElement.dataset.job + '/' + document.activeElement.dataset.action`); got == job+"/delete" {
			break
		}
	}
	if got != job+"/delete" {
		t.Errorf("focus after closing the dialog over a rebuilt row = %q, want %q", got, job+"/delete")
	}

	// A save keeps its mark for its own six seconds: the timer of a save
	// three seconds earlier does not take it away.
	saveJob := func(name string) {
		t.Helper()
		err := chromedp.Do(ctx,
			chromedp.Click(chromedp.CSS(`#btn-form`)),
			chromedp.SendKeys(chromedp.CSS(`#jobName`), name),
			chromedp.SendKeys(chromedp.CSS(`#jobSchedule`), "@hourly"),
			chromedp.SendKeys(chromedp.CSS(`#jobCommand`), "echo hi"),
			chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
			chromedp.WaitVisible(chromedp.CSS(fmt.Sprintf(`#jobs tbody tr.just-saved[data-job-name=%q]`, name))),
		)
		if err != nil {
			t.Fatalf("save %s: %v", name, err)
		}
	}
	first := time.Now()
	saveJob(job + "-a")
	time.Sleep(3 * time.Second)
	saveJob(job + "-b")
	time.Sleep(time.Until(first.Add(6500 * time.Millisecond)))
	if got = read("read the mark", fmt.Sprintf(`String(!!document.querySelector('#jobs tbody tr.just-saved[data-job-name=%q]'))`, job+"-b")); got != "true" {
		t.Error("the earlier save's timer removed the later save's mark")
	}

	// The banner text stays put while the failure reason alternates, so
	// its live region is not read out on every tick.
	got = read("drive the connection banner", `(() => {
		connection.failed('no connection to the daemon');
		connection.failed('no connection to the daemon');
		const first = document.getElementById('connBanner').textContent;
		connection.failed('HTTP 502');
		const second = document.getElementById('connBanner').textContent;
		connection.ok();
		return String(first === second); })()`)
	if got != "true" {
		t.Error("the connection banner text changes when the failure reason alternates")
	}

	// A message row is not the sticky Actions cell.
	got = read("search for nothing", `(() => { const s = document.getElementById('jobSearch');
		s.value = 'no-such-job-e2e'; s.dispatchEvent(new Event('input'));
		const p = getComputedStyle(document.querySelector('#jobs tbody td.empty')).position;
		s.value = ''; s.dispatchEvent(new Event('input'));
		return p; })()`)
	if got == "sticky" {
		t.Error("the empty-search message cell is sticky like the Actions column")
	}

	// A create that finishes after the user has opened another job for
	// editing is still confirmed as a create.
	late := job + "-late"
	err = chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`#btn-form`)),
		chromedp.SendKeys(chromedp.CSS(`#jobName`), late),
		chromedp.SendKeys(chromedp.CSS(`#jobSchedule`), "@hourly"),
		chromedp.SendKeys(chromedp.CSS(`#jobCommand`), "echo hi"),
	)
	if err != nil {
		t.Fatalf("fill the form: %v", err)
	}
	stubNextJobRequest(t, `await new Promise(r => { window.__release = r; }); return f(u, o);`)
	err = chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		chromedp.Click(chromedp.CSS(`#btn-jobs`)),
		chromedp.Click(chromedp.CSS(fmt.Sprintf(`#jobs tbody button[data-action="edit"][data-job=%q]`, job))),
	)
	if err != nil {
		t.Fatalf("create and open another job: %v", err)
	}
	if _, err = chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](`window.__release()`)); err != nil {
		t.Fatalf("answer the held request: %v", err)
	}
	waitJobRequest(t)
	want := `Job "` + late + `" created.`
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if got = read("read the toast", `document.querySelector('#notice.visible')?.textContent ?? ''`); strings.HasPrefix(got, `Job "`+late) {
			break
		}
	}
	if !strings.HasPrefix(got, want) {
		t.Errorf("toast after a late create = %q, want %q", got, want)
	}

	// A refusal that arrives after the user opened another job for editing
	// comes as a toast that names the job; the other job's fields stay as
	// they are.
	err = chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`#btn-form`)),
		chromedp.Click(chromedp.CSS(`#formClearBtn`)),
		chromedp.SendKeys(chromedp.CSS(`#jobName`), late+"-2"),
		chromedp.SendKeys(chromedp.CSS(`#jobSchedule`), "every tuesday"),
		chromedp.SendKeys(chromedp.CSS(`#jobCommand`), "echo hi"),
	)
	if err != nil {
		t.Fatalf("fill the form: %v", err)
	}
	stubNextJobRequest(t, `await new Promise(r => { window.__release = r; }); return f(u, o);`)
	err = chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		chromedp.Click(chromedp.CSS(`#btn-jobs`)),
		chromedp.Click(chromedp.CSS(fmt.Sprintf(`#jobs tbody button[data-action="edit"][data-job=%q]`, job))),
	)
	if err != nil {
		t.Fatalf("submit and open another job: %v", err)
	}
	if _, err = chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](`window.__release()`)); err != nil {
		t.Fatalf("answer the held request: %v", err)
	}
	waitJobRequest(t)
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		got = read("read the feedback", `[document.querySelector('#notice.visible')?.textContent ?? '',
			String(document.getElementById('jobSchedule').hasAttribute('aria-invalid'))].join('|')`)
		if strings.Contains(got, "was not created: invalid schedule: ") {
			break
		}
	}
	if !strings.HasPrefix(got, `Job "`+late+`-2" was not created: invalid schedule: `) || !strings.HasSuffix(got, "|false") {
		t.Errorf("late refusal while editing another job: toast|field marked = %q, want the reason in a toast and the field unmarked", got)
	}

	// A late refusal of any kind names its job: here the user has changed
	// the form meanwhile, and the server refuses a name the config owns.
	err = chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`#notice .notice-close`)),
		chromedp.WaitNotPresent(chromedp.CSS(`#notice.visible`)),
		chromedp.Sleep(300*time.Millisecond), // its fade-out
		chromedp.Click(chromedp.CSS(`#formClearBtn`)),
		chromedp.SendKeys(chromedp.CSS(`#jobName`), "e2e-web-feedback-seed"),
		chromedp.SendKeys(chromedp.CSS(`#jobSchedule`), "@hourly"),
		chromedp.SendKeys(chromedp.CSS(`#jobCommand`), "echo hi"),
	)
	if err != nil {
		t.Fatalf("fill the form: %v", err)
	}
	stubNextJobRequest(t, `await new Promise(r => { window.__release = r; }); return f(u, o);`)
	err = chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		chromedp.SendKeys(chromedp.CSS(`#jobCommand`), " again"),
	)
	if err != nil {
		t.Fatalf("submit and change the form: %v", err)
	}
	if _, err = chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](`window.__release()`)); err != nil {
		t.Fatalf("answer the held request: %v", err)
	}
	waitJobRequest(t)
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if got = read("read the toast", `document.querySelector('#notice.visible')?.textContent ?? ''`); strings.HasPrefix(got, `Job "e2e-web-feedback-seed" was not created: `) {
			break
		}
	}
	if !strings.HasPrefix(got, `Job "e2e-web-feedback-seed" was not created: `) {
		t.Errorf("late refusal of a config-owned name = %q, want it to name the job", got)
	}

	// A late network failure names its job as well.
	err = chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`#notice .notice-close`)),
		chromedp.WaitNotPresent(chromedp.CSS(`#notice.visible`)),
		chromedp.Sleep(300*time.Millisecond), // its fade-out
		chromedp.Click(chromedp.CSS(`#formClearBtn`)),
		chromedp.SendKeys(chromedp.CSS(`#jobName`), late+"-3"),
		chromedp.SendKeys(chromedp.CSS(`#jobSchedule`), "@hourly"),
		chromedp.SendKeys(chromedp.CSS(`#jobCommand`), "echo hi"),
	)
	if err != nil {
		t.Fatalf("fill the form: %v", err)
	}
	stubNextJobRequest(t, `await new Promise(r => { window.__release = r; }); throw new TypeError('offline');`)
	err = chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		chromedp.Click(chromedp.CSS(`#btn-jobs`)),
	)
	if err != nil {
		t.Fatalf("submit and leave the form: %v", err)
	}
	if _, err = chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](`window.__release()`)); err != nil {
		t.Fatalf("answer the held request: %v", err)
	}
	waitJobRequest(t)
	want = `Job "` + late + `-3" was not created: Network error — request failed.`
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if got = read("read the toast", `document.querySelector('#notice.visible')?.textContent ?? ''`); strings.HasPrefix(got, want) {
			break
		}
	}
	if !strings.HasPrefix(got, want) {
		t.Errorf("late network failure: toast = %q, want %q", got, want)
	}

	// A late refusal of a name far over the limit names it shortened, so
	// the toast and its Dismiss button stay on the screen.
	err = chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`#notice .notice-close`)),
		chromedp.WaitNotPresent(chromedp.CSS(`#notice.visible`)),
		chromedp.Sleep(300*time.Millisecond), // its fade-out
		chromedp.Click(chromedp.CSS(`#btn-form`)),
		chromedp.Click(chromedp.CSS(`#formClearBtn`)),
	)
	if err != nil {
		t.Fatalf("clear the form: %v", err)
	}
	// An emoji at code point 59, where a cut by UTF-16 units would split it.
	read("type a very long name", `(document.getElementById('jobName').value = 'x'.repeat(58) + '\u{1F600}' + 'x'.repeat(2940), '')`)
	err = chromedp.Do(ctx,
		chromedp.SendKeys(chromedp.CSS(`#jobSchedule`), "@hourly"),
		chromedp.SendKeys(chromedp.CSS(`#jobCommand`), "echo hi"),
	)
	if err != nil {
		t.Fatalf("fill the form: %v", err)
	}
	stubNextJobRequest(t, `await new Promise(r => { window.__release = r; }); return f(u, o);`)
	err = chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		chromedp.Click(chromedp.CSS(`#btn-jobs`)),
	)
	if err != nil {
		t.Fatalf("submit and leave the form: %v", err)
	}
	if _, err = chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](`window.__release()`)); err != nil {
		t.Fatalf("answer the held request: %v", err)
	}
	waitJobRequest(t)
	want = `Job "` + strings.Repeat("x", 58) + "\U0001F600…\" was not created: "
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if got = read("read the toast", `document.querySelector('#notice.visible')?.textContent ?? ''`); strings.HasPrefix(got, want) {
			break
		}
	}
	if !strings.HasPrefix(got, want) {
		t.Errorf("late refusal of a long name: toast = %.120q, want prefix %q", got, want)
	}
	if got = read("check Dismiss is on screen", `(() => { const r = document.querySelector('#notice .notice-close').getBoundingClientRect();
		return String(r.top >= 0 && r.bottom <= innerHeight); })()`); got != "true" {
		t.Error("the toast for a long name pushes Dismiss off the screen")
	}

	// A name without break points wraps inside the toast.
	got = read("show a long name", `(() => { toast.success('Job "' + 'x'.repeat(256) + '" created.');
		const n = document.getElementById('notice'); return String(n.scrollWidth <= n.clientWidth); })()`)
	if got != "true" {
		t.Error("a 256-character job name runs past the toast's edge")
	}

	// Refreshes that fail after a newer one succeeded report no failure: the
	// data on screen is the newer one's.
	read("fail two refreshes a newer one outran", `(window.__sup = '', (async () => {
		const f = window.fetch, held = [];
		window.fetch = (u, o) => String(u).includes('/api/dashboard') && held.length < 2
			? new Promise((_, reject) => held.push(reject)) : f(u, o);
		const outrun = [refresh(), refresh()];
		await refresh();
		window.fetch = f;
		held.forEach(reject => reject(new TypeError('offline')));
		await Promise.all(outrun);
		window.__sup = String(document.getElementById('connBanner').hidden);
	})(), '')`)
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if got = read("read the banner", `window.__sup`); got != "" {
			break
		}
	}
	if got != "true" {
		t.Errorf("banner hidden after outrun refreshes failed = %q, want true", got)
	}

	for _, d := range []time.Duration{
		0, 999, 1500, 1234567, 1500 * time.Microsecond, 2*time.Second + 500*time.Millisecond,
		10 * time.Second, 90 * time.Minute, 24 * time.Hour, -3 * time.Second,
		time.Minute + 500, time.Hour + 1, 1500*time.Microsecond + 7,
	} {
		got = read("format a duration", fmt.Sprintf(`formatGoDuration(%d)`, int64(d)))
		if got != d.String() {
			t.Errorf("formatGoDuration(%d) = %q, Go prints %q", int64(d), got, d.String())
		}
	}

	// An empty list reads as "not set", like an empty string.
	got = read("render an empty list", `(() => { renderConfigTable({config: {Global: {EmptyList: []}}, durations: []});
		return document.querySelector('#configTable tbody tr td:last-child .visually-hidden')?.textContent ?? ''; })()`)
	if got != "not set" {
		t.Errorf("Config value of an empty list = %q, want %q", got, "not set")
	}
}
