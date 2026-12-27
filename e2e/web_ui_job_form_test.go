//go:build e2e && unix

// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package e2e

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestE2E_WebUI_JobFormAndConfig drives the real web UI through the
// defects of https://github.com/lufox-digital/ofelia/issues/1010:
//
//   - a second click on the submit button, or Enter in a field, while a save
//     is in flight sends no second request, and the button shows it is busy;
//   - a save that gets no answer ends after a bounded wait, with a message
//     that does not claim the job was not saved;
//   - a save that finishes after the user opened another job leaves that
//     job's form and the tab alone;
//   - an option whose list is unset (null in /api/config) has its row.
//
// The request is held in the page by wrapping fetch, as in
// web_ui_feedback_test.go: the delay is what the test needs, the server
// still answers every request.
func TestE2E_WebUI_JobFormAndConfig(t *testing.T) {
	t.Parallel()

	browserPath := chromeExecutable()
	if browserPath == "" {
		t.Skip("no Chrome/Chromium executable found; skipping browser-driven UI test")
	}

	addr := reserveLoopbackAddr(t)
	configPath := writeConfig(t, `[global]
  log-level = info

[job-local "e2e-form-seed"]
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
	ctx, cancelTimeout := context.WithTimeout(browserCtx, 150*time.Second)
	t.Cleanup(cancelTimeout)

	read := func(what, expr string) string {
		t.Helper()
		got, err := chromedp.Run(ctx, chromedp.Evaluate[string](expr))
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		return got
	}
	waitFor := func(what, expr string, d time.Duration) {
		t.Helper()
		if err := chromedp.Do(ctx, chromedp.Poll[chromedp.Void](expr, chromedp.WithPollingTimeout(d))); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	// Every save request (/api/jobs/create or /update) is counted, and held
	// until window.__release() while window.__hold is set. A held request
	// ends early only when its signal aborts it. While window.__holdLists is
	// set, the answers with the job list wait for window.__releaseLists(n),
	// which hands over those of the first n requests.
	const hold = `(() => { const f = window.fetch; window.__saves = 0; window.__hold = true;
		let lists = [];
		window.__releaseLists = n => {
			lists.filter(l => l.seq <= n).forEach(l => l.send());
			lists = lists.filter(l => l.seq > n);
		};
		window.fetch = (u, o) => {
			if (window.__holdLists && String(u).startsWith('/api/dashboard')) {
				const seq = refreshSeq, answer = f(u, o);
				return new Promise(resolve => lists.push({seq, send: () => resolve(answer)}));
			}
			if (!/^\/api\/jobs\/(create|update)$/.test(String(u))) return f(u, o);
			window.__saves++;
			if (!window.__hold) return f(u, o);
			return new Promise((resolve, reject) => {
				o?.signal?.addEventListener('abort', () => reject(o.signal.reason));
				window.__release = () => resolve(f(u, o));
			});
		}; })()`
	const busy = `document.getElementById('formSubmitBtn').getAttribute('aria-busy') === 'true'`

	err := chromedp.Do(ctx,
		chromedp.Navigate("http://"+addr+"/"),
		chromedp.WaitVisible(chromedp.CSS(`#jobs tbody button.job-name`)),
		chromedp.Evaluate[chromedp.Void](hold),
	)
	if err != nil {
		t.Fatalf("load the UI: %v", err)
	}

	// 1. A double click and an Enter send one request.
	err = chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`#btn-form`)),
		chromedp.SendKeys(chromedp.CSS(`#jobName`), "e2e-form-new"),
		chromedp.SendKeys(chromedp.CSS(`#jobSchedule`), "@hourly"),
		chromedp.SendKeys(chromedp.CSS(`#jobCommand`), "echo new"),
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		chromedp.SendKeys(chromedp.CSS(`#jobCommand`), "\r"),
	)
	if err != nil {
		t.Fatalf("submit twice: %v", err)
	}
	if got := read("count the saves", `String(window.__saves) + '|' + String(`+busy+`)`); got != "1|true" {
		t.Fatalf("save requests|button busy while the first is in flight = %q, want 1|true", got)
	}
	// The repeats on the unchanged form are silent: the button shows the
	// save. (A toast fills its live region 50 ms after it is shown.)
	time.Sleep(300 * time.Millisecond)
	if got := read("read the live region", `document.getElementById('liveStatus').textContent`); strings.HasPrefix(got, "A save is still in progress") {
		t.Fatalf("a double click on the unchanged form announced %q, want silence", got)
	}
	if _, err = chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](`window.__release()`)); err != nil {
		t.Fatalf("answer the held save: %v", err)
	}
	waitFor("the created job is marked", `!!document.querySelector('#jobs tbody tr.just-saved[data-job-name="e2e-form-new"]')`, 15*time.Second)
	if got := read("count the saves", `String(window.__saves) + '|' + String(`+busy+`)`); got != "1|false" {
		t.Fatalf("save requests|button busy after the answer = %q, want 1|false", got)
	}

	// 2. A save that finishes after the user opened another job leaves
	// that job's form and the Job form tab alone. INI jobs cannot be
	// edited in the UI, so the two jobs are created through it: a above,
	// b here, unheld.
	err = chromedp.Do(ctx,
		chromedp.Evaluate[chromedp.Void](`window.__hold = false`),
		chromedp.Evaluate[chromedp.Void](`void apiPost('/api/jobs/create',
			{name: 'e2e-form-b', type: 'local', schedule: '@hourly', command: 'echo b'}).then(() => refresh())`),
		chromedp.WaitVisible(chromedp.CSS(`#jobs tbody button[data-action="edit"][data-job="e2e-form-b"]`)),
		chromedp.Evaluate[chromedp.Void](`window.__hold = true`),
	)
	if err != nil {
		t.Fatalf("create job b: %v", err)
	}
	for i, step := range []chromedp.Action[chromedp.Void]{
		chromedp.Click(chromedp.CSS(`#jobs tbody button[data-action="edit"][data-job="e2e-form-new"]`)),
		chromedp.Evaluate[chromedp.Void](`document.getElementById('jobCommand').value = 'echo new2'`),
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		chromedp.Evaluate[chromedp.Void](`window.__savesAt = window.__saves`),
		chromedp.Click(chromedp.CSS(`#btn-jobs`)),
		chromedp.Click(chromedp.CSS(`#jobs tbody button[data-action="edit"][data-job="e2e-form-b"]`)),
		chromedp.Evaluate[chromedp.Void](`document.getElementById('jobCommand').value = 'echo b-unsaved'`),
		// b's submit (Enter) while a's save runs sends nothing and says why.
		chromedp.SendKeys(chromedp.CSS(`#jobCommand`), "\r"),
		chromedp.Poll[chromedp.Void](`document.getElementById('liveStatus').textContent.startsWith('A save is still in progress')
			&& window.__saves === window.__savesAt`, chromedp.WithPollingTimeout(5*time.Second)),
		chromedp.Evaluate[chromedp.Void](`window.__release()`),
	} {
		stepCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err = chromedp.Do(stepCtx, step)
		cancel()
		if err != nil {
			t.Fatalf("save a, then open b (step %d): %v", i, err)
		}
	}
	waitFor("the update of the first job is confirmed", `document.getElementById('liveStatus').textContent === 'Job "e2e-form-new" updated.'`, 15*time.Second)
	got := read("read the form", `[document.getElementById('btn-form').getAttribute('aria-selected'),
		document.getElementById('editBadge').textContent, document.getElementById('jobName').value,
		document.getElementById('jobCommand').value].join('|')`)
	if got != "true|e2e-form-b|e2e-form-b|echo b-unsaved" {
		t.Fatalf("after a late save: form tab selected|badge|name|command = %q, want b's unsaved edit kept on the form tab", got)
	}
	// The form still edits b: its submit is an update, not a create.
	if _, err = chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](`window.__hold = false`)); err != nil {
		t.Fatalf("stop holding: %v", err)
	}
	err = chromedp.Do(ctx, chromedp.Click(chromedp.CSS(`#formSubmitBtn`)))
	if err != nil {
		t.Fatalf("save b: %v", err)
	}
	waitFor("the update of b is confirmed", `document.getElementById('liveStatus').textContent === 'Job "e2e-form-b" updated.'`, 15*time.Second)

	// A save that finishes after the user only went to another tab clears
	// the form for the next job and leaves the user on that tab.
	err = chromedp.Do(ctx,
		chromedp.Evaluate[chromedp.Void](`window.__hold = true`),
		chromedp.Click(chromedp.CSS(`#btn-form`)),
		chromedp.SendKeys(chromedp.CSS(`#jobName`), "e2e-form-away"),
		chromedp.SendKeys(chromedp.CSS(`#jobSchedule`), "@hourly"),
		chromedp.SendKeys(chromedp.CSS(`#jobCommand`), "echo away"),
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		chromedp.Click(chromedp.CSS(`#btn-config`)),
		chromedp.Evaluate[chromedp.Void](`window.__release()`),
	)
	if err != nil {
		t.Fatalf("save and go to the Config tab: %v", err)
	}
	waitFor("the create is confirmed", `document.getElementById('liveStatus').textContent === 'Job "e2e-form-away" created.'`, 15*time.Second)
	got = read("read the form", `[document.getElementById('btn-config').getAttribute('aria-selected'),
		document.getElementById('jobName').value, document.getElementById('formSubmitBtn').textContent].join('|')`)
	if got != "true|"+"|Create Job" {
		t.Fatalf("after a save while on another tab: config tab selected|name|button = %q, want the Config tab kept and the form cleared", got)
	}

	// A create that finishes while the user corrects the same form keeps
	// the correction and turns the form into an edit of the new job.
	err = chromedp.Do(ctx,
		chromedp.Evaluate[chromedp.Void](`window.__hold = true`),
		chromedp.Click(chromedp.CSS(`#btn-form`)),
		chromedp.SendKeys(chromedp.CSS(`#jobName`), "e2e-form-typed"),
		chromedp.SendKeys(chromedp.CSS(`#jobSchedule`), "@hourly"),
		chromedp.SendKeys(chromedp.CSS(`#jobCommand`), "echo typed"),
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		chromedp.SendKeys(chromedp.CSS(`#jobCommand`), " again"),
		chromedp.Evaluate[chromedp.Void](`window.__release()`),
	)
	if err != nil {
		t.Fatalf("save and type on: %v", err)
	}
	waitFor("the create is confirmed", `document.getElementById('liveStatus').textContent === 'Job "e2e-form-typed" created.'`, 15*time.Second)
	got = read("read the form", `[document.getElementById('jobCommand').value, String(document.getElementById('jobName').readOnly),
		document.getElementById('formSubmitBtn').textContent].join('|')`)
	if got != "echo typed again|true|Update Job" {
		t.Fatalf("after a create while typing on: command|name read-only|button = %q, want the correction kept in an edit of the new job", got)
	}
	err = chromedp.Do(ctx,
		chromedp.Evaluate[chromedp.Void](`window.__hold = false; window.__holdLists = true`),
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
	)
	if err != nil {
		t.Fatalf("save the correction: %v", err)
	}
	waitFor("the correction is saved as an update", `document.getElementById('liveStatus').textContent === 'Job "e2e-form-typed" updated.'`, 15*time.Second)

	// 3. The next save does not wait for the job list that the page loads
	// after the last one. The arrival of that list does not end the save, and
	// it leaves the tab and the focus alone. A save without an answer ends
	// after the bounded wait.
	err = chromedp.Do(ctx,
		chromedp.Evaluate[chromedp.Void](`window.__hold = true; window.__savesAt = window.__saves`),
		chromedp.Click(chromedp.CSS(`#btn-form`)),
		chromedp.SendKeys(chromedp.CSS(`#jobName`), "e2e-form-hang"),
		chromedp.SendKeys(chromedp.CSS(`#jobSchedule`), "@hourly"),
		chromedp.SendKeys(chromedp.CSS(`#jobCommand`), "echo hang"),
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
	)
	if err != nil {
		t.Fatalf("submit a save that hangs: %v", err)
	}
	const running = `String(window.__saves - window.__savesAt) + '|' + String(` + busy + `)`
	if got = read("count the saves", running); got != "1|true" {
		t.Fatalf("save requests|button busy while the job list still loads = %q, want 1|true", got)
	}
	// arrive hands over the lists of all requests up to the expression n.
	arrive := func(n string) {
		t.Helper()
		if _, err := chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](`window.__listAt = `+n+`; window.__releaseLists(window.__listAt)`)); err != nil {
			t.Fatalf("answer the held job lists: %v", err)
		}
		waitFor("the job list arrives", `adoptedSeq >= window.__listAt`, 15*time.Second)
	}
	if _, err = chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](`document.getElementById('jobCommand').focus(); window.__holdLists = false`)); err != nil {
		t.Fatalf("go back to a field: %v", err)
	}
	arrive(`refreshSeq`)
	if got = read("count the saves", running); got != "1|true" {
		t.Fatalf("save requests|button busy after the job list arrived = %q, want 1|true", got)
	}
	if got = read("read the tab and the focus", `document.getElementById('btn-form').getAttribute('aria-selected') + '|' + document.activeElement.id`); got != "true|jobCommand" {
		t.Fatalf("form tab selected|focus after the job list arrived = %q, want true|jobCommand", got)
	}
	waitFor("the hanging save ends", `!(`+busy+`)`, 40*time.Second)
	// The toast fills its live region 50 ms after it clears it.
	waitFor("the timeout is reported", `document.getElementById('liveAlert').textContent !== ''`, 5*time.Second)
	got = read("read the timeout feedback", `document.getElementById('liveAlert').textContent`)
	if !strings.Contains(got, "No answer from the server") || !strings.Contains(got, "Check the Jobs list") || strings.Contains(got, "not created") {
		t.Fatalf("timeout message = %q, want it to say there was no answer, to check the list, and not claim the job was not created", got)
	}

	// 4. Of two quick saves, the focus goes to the job of the last one, also
	// when the list for the first one arrives after both. The first save is
	// the form that is still there from the timeout.
	err = chromedp.Do(ctx,
		chromedp.Evaluate[chromedp.Void](`window.__hold = false; window.__holdLists = true`),
		chromedp.Click(chromedp.CSS(`#notice .notice-close`)), // it covers the button
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		chromedp.Poll[chromedp.Void](`document.getElementById('liveStatus').textContent === 'Job "e2e-form-hang" created.'`, chromedp.WithPollingTimeout(15*time.Second)),
		chromedp.Evaluate[chromedp.Void](`window.__firstList = refreshSeq`),
		chromedp.Click(chromedp.CSS(`#btn-form`)),
		chromedp.SendKeys(chromedp.CSS(`#jobName`), "e2e-form-last"),
		chromedp.SendKeys(chromedp.CSS(`#jobSchedule`), "@hourly"),
		chromedp.SendKeys(chromedp.CSS(`#jobCommand`), "echo last"),
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		chromedp.Poll[chromedp.Void](`document.getElementById('liveStatus').textContent === 'Job "e2e-form-last" created.'`, chromedp.WithPollingTimeout(15*time.Second)),
		chromedp.Evaluate[chromedp.Void](`window.__holdLists = false`),
	)
	if err != nil {
		t.Fatalf("save two jobs quickly: %v", err)
	}
	arrive(`window.__firstList`)
	arrive(`refreshSeq`)
	if got = read("read the focus", `document.activeElement.dataset.job + '/' + document.activeElement.dataset.action`); got != "e2e-form-last/history" {
		t.Fatalf("focus after two quick saves = %q, want the name of the last job", got)
	}

	// 5. An unset list option has its row in the Config tab; job
	// collections and the webhook manager, which the server sends as null
	// too, do not.
	err = chromedp.Do(ctx, chromedp.Click(chromedp.CSS(`#btn-config`)))
	if err != nil {
		t.Fatalf("open the Config tab: %v", err)
	}
	waitFor("the Config tab shows rows", `document.querySelectorAll('#configTable tbody tr').length > 0`, 15*time.Second)
	got = read("read the config rows", `Array.from(document.querySelectorAll('#configTable tbody tr'))
		.map(r => r.cells[0].textContent + '=' + r.cells[1].textContent).join('\n')`)
	if !strings.Contains(got, "Global.WebTrustedProxies=—not set") {
		t.Errorf("Config tab has no 'not set' row for Global.WebTrustedProxies; rows:\n%s", got)
	}
	for _, line := range strings.Split(got, "\n") {
		key, _, _ := strings.Cut(line, "=")
		if strings.HasSuffix(strings.SplitN(key, ".", 2)[0], "Jobs") || key == "WebhookConfigs.Manager" {
			t.Errorf("Config tab shows %q; job collections and the webhook manager are not options", line)
		}
	}
}
