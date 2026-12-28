//go:build e2e && unix

// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package e2e

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestE2E_WebUI_EditAfterDelete covers the Edit form after a job has been
// deleted, while the job list on the page is still from before that. The
// daemon creates a job that an update names and that does not exist, so a
// form with the values of a deleted job would bring it back, or overwrite a
// new job of the same name.
func TestE2E_WebUI_EditAfterDelete(t *testing.T) {
	t.Parallel()

	browserPath := chromeExecutable()
	if browserPath == "" {
		t.Skip("no Chrome/Chromium executable found; skipping browser-driven UI test")
	}

	addr := reserveLoopbackAddr(t)
	configPath := writeConfig(t, `[global]
  log-level = info

[job-local "e2e-deleted-seed"]
  schedule = @hourly
  command = echo seed
`)
	daemon := startDaemon(t, configPath, "--enable-web", "--web-address="+addr)
	t.Cleanup(func() { daemon.shutdown(t, 15*time.Second) })

	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(),
		append(chromedp.DefaultExecAllocatorOptions[:], chromedp.ExecPath(browserPath), chromedp.WindowSize(1280, 1000))...)
	t.Cleanup(cancelAlloc)
	browserCtx, cancelBrowser := chromedp.NewContext(allocCtx)
	t.Cleanup(cancelBrowser)
	ctx, cancelTimeout := context.WithTimeout(browserCtx, 90*time.Second)
	t.Cleanup(cancelTimeout)

	do := func(what string, actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		for _, action := range actions {
			if err := chromedp.Do(ctx, action); err != nil {
				t.Fatalf("%s: %v", what, err)
			}
		}
	}
	read := func(what, expr string) string {
		t.Helper()
		got, err := chromedp.Run(ctx, chromedp.Evaluate[string](expr))
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		return got
	}
	button := func(job, action string) string {
		return fmt.Sprintf(`#jobs tbody button[data-action=%q][data-job=%q]`, action, job)
	}
	confirmed := func(job, past string) chromedp.Action[chromedp.Void] {
		return chromedp.Poll[chromedp.Void](fmt.Sprintf(`document.getElementById('liveStatus').textContent === 'Job "%s" %s.'`, job, past),
			chromedp.WithPollingTimeout(15*time.Second))
	}
	create := func(job, command string) {
		t.Helper()
		do("create "+job,
			chromedp.Click(chromedp.CSS(`#btn-form`)),
			chromedp.Click(chromedp.CSS(`#formClearBtn`)),
			chromedp.SendKeys(chromedp.CSS(`#jobName`), job),
			chromedp.SendKeys(chromedp.CSS(`#jobSchedule`), "@hourly"),
			chromedp.SendKeys(chromedp.CSS(`#jobCommand`), command),
			chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
			confirmed(job, "created"),
		)
	}
	remove := func(job string) {
		t.Helper()
		do("delete "+job,
			chromedp.Click(chromedp.CSS(`#btn-jobs`)),
			chromedp.Click(chromedp.CSS(button(job, "delete"))),
			chromedp.Click(chromedp.CSS(`#confirmOk`)),
			confirmed(job, "deleted"),
		)
	}
	const form = `[document.querySelector('.tabs [aria-selected="true"]').id, document.getElementById('jobName').value,
		document.getElementById('jobCommand').value, document.getElementById('formSubmitBtn').textContent.trim()].join('|')`

	const updated, plain, open = "e2e-deleted-updated", "e2e-deleted-plain", "e2e-deleted-open"
	do("load the UI",
		chromedp.Navigate("http://"+addr+"/"),
		chromedp.WaitVisible(chromedp.CSS(`#jobs tbody button.job-name`)),
	)
	for _, job := range []string{updated, plain, open} {
		create(job, "echo old")
		do("wait for "+job, chromedp.Click(chromedp.CSS(`#btn-jobs`)), chromedp.WaitVisible(chromedp.CSS(button(job, "edit"))))
	}
	// From here on the job list stays as it is: every request for it fails.
	do("fail the job list", chromedp.Evaluate[chromedp.Void](`(() => { const f = window.fetch; window.__failDash = true;
		window.fetch = (u, o) => window.__failDash && String(u).startsWith('/api/dashboard')
			? Promise.resolve(new Response('', {status: 503})) : f(u, o); })()`))

	// Updated, then deleted: its row is still there, but Edit does not open
	// the form.
	do("update the job",
		chromedp.Click(chromedp.CSS(button(updated, "edit"))),
		chromedp.WaitVisible(chromedp.CSS(`#jobCommand`)),
		chromedp.SendKeys(chromedp.CSS(`#jobCommand`), " updated"),
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		confirmed(updated, "updated"),
	)
	remove(updated)
	do("edit the deleted job", chromedp.Click(chromedp.CSS(button(updated, "edit"))))
	if got := read("read the form", form); got != "btn-jobs|||Create Job" {
		t.Errorf("Edit on the row of a deleted job: tab|name|command|button = %q, want the Jobs tab and an empty form", got)
	}
	do("wait for the notice that the job was deleted", chromedp.Poll[chromedp.Void](
		fmt.Sprintf(`document.getElementById('liveStatus').textContent === 'Job "%s" was deleted. The job list is not up to date yet.'`, updated),
		chromedp.WithPollingTimeout(15*time.Second)))

	// Created again: Edit shows the new job, with and without an update of
	// the old one before.
	remove(plain)
	for _, job := range []string{updated, plain} {
		create(job, "echo new")
		do("edit the new job",
			chromedp.Click(chromedp.CSS(`#btn-jobs`)),
			chromedp.Click(chromedp.CSS(button(job, "edit"))),
			chromedp.WaitVisible(chromedp.CSS(`#jobCommand`)),
		)
		if got, want := read("read the form", form), "btn-form|"+job+"|echo new|Update Job"; got != want {
			t.Errorf("Edit on the old row of a job that was created again: tab|name|command|button = %q, want %q", got, want)
		}
	}

	// Deleted while the form edits it: the form does not keep its values.
	do("open the job, then go to the Jobs tab",
		chromedp.Click(chromedp.CSS(`#btn-jobs`)),
		chromedp.Click(chromedp.CSS(button(open, "edit"))),
		chromedp.WaitVisible(chromedp.CSS(`#jobCommand`)),
	)
	remove(open)
	do("go back to the form", chromedp.Click(chromedp.CSS(`#btn-form`)))
	if got := read("read the form", form); got != "btn-form|||Create Job" {
		t.Errorf("form after its job was deleted: tab|name|command|button = %q, want an empty form for a new job", got)
	}

	// The next job list takes the row of the deleted job away.
	do("answer the job list", chromedp.Evaluate[chromedp.Void](`window.__failDash = false; void refresh()`),
		chromedp.Click(chromedp.CSS(`#btn-jobs`)),
		chromedp.WaitNotPresent(chromedp.CSS(button(open, "edit"))),
		chromedp.Click(chromedp.CSS(button(updated, "edit"))),
		chromedp.WaitVisible(chromedp.CSS(`#jobCommand`)),
	)
	if got, want := read("read the form", form), "btn-form|"+updated+"|echo new|Update Job"; got != want {
		t.Errorf("Edit after the new job list: tab|name|command|button = %q, want %q", got, want)
	}
}
