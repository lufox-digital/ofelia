//go:build e2e && unix

// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package e2e

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"golang.org/x/crypto/bcrypt"
)

// TestE2E_WebUI_BehindPathPrefix uses the web UI through a reverse proxy that
// serves it below a path and removes that path (#1043). Every request of the
// page has to stay below the path: outside of it, another service answers.
func TestE2E_WebUI_BehindPathPrefix(t *testing.T) {
	t.Parallel()

	browserPath := chromeExecutable()
	if browserPath == "" {
		t.Skip("no Chrome/Chromium executable found; skipping browser-driven UI test")
	}

	const username, password = "admin", "e2e-prefix-password"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	addr := reserveLoopbackAddr(t)
	configPath := writeConfig(t, `[global]
  log-level = info
  web-auth-enabled = true
  web-username = `+username+`
  web-password-hash = `+string(hash)+`

[job-local "e2e-prefix-seed"]
  schedule = @hourly
  command = echo seed
`)
	daemon := startDaemon(t, configPath, "--enable-web", "--web-address="+addr)
	t.Cleanup(func() { daemon.shutdown(t, 15*time.Second) })

	const prefix = "/tools/ofelia"
	var (
		mu              sync.Mutex
		inside, outside []string
	)
	upstream := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: addr})
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, ok := strings.CutPrefix(r.URL.Path, prefix+"/")
		mu.Lock()
		if ok {
			inside = append(inside, "/"+path)
			if r.URL.Query().Has("history") {
				inside = append(inside, "/"+path+"?history")
			}
		} else {
			outside = append(outside, r.Method+" "+r.URL.Path)
		}
		mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		http.StripPrefix(prefix, upstream).ServeHTTP(w, r)
	}))
	t.Cleanup(proxy.Close)

	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(),
		append(chromedp.DefaultExecAllocatorOptions[:], chromedp.ExecPath(browserPath), chromedp.WindowSize(1280, 1000))...)
	t.Cleanup(cancelAlloc)
	browserCtx, cancelBrowser := chromedp.NewContext(allocCtx)
	t.Cleanup(cancelBrowser)
	ctx, cancelTimeout := context.WithTimeout(browserCtx, 90*time.Second)
	t.Cleanup(cancelTimeout)

	do := func(what string, actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		if err := chromedp.Do(ctx, actions...); err != nil {
			mu.Lock()
			defer mu.Unlock()
			t.Fatalf("%s: %v; requests outside of the path: %q", what, err, outside)
		}
	}
	poll := func(expr string) chromedp.Action[chromedp.Void] {
		return chromedp.Poll[chromedp.Void](expr, chromedp.WithPollingTimeout(15*time.Second))
	}
	const job = "e2e-prefix-job"
	// Finds and clicks the button in one step: a refresh builds the rows again,
	// and a click on a button found before that has no effect.
	action := func(name string) chromedp.Action[chromedp.Void] {
		return poll(fmt.Sprintf(`(() => { const b = document.querySelector('#jobs tbody button[data-action=%q][data-job=%q]');
			b?.click(); return Boolean(b); })()`, name, job))
	}
	confirmed := func(past string) chromedp.Action[chromedp.Void] {
		return poll(fmt.Sprintf(`document.getElementById('liveStatus').textContent === 'Job "%s" %s.'`, job, past))
	}

	do("sign in",
		chromedp.Navigate(proxy.URL+prefix+"/"),
		poll(`document.getElementById('loginDialog').open`),
		chromedp.SendKeys(chromedp.CSS(`#loginUser`), username),
		chromedp.SendKeys(chromedp.CSS(`#loginPass`), password),
		chromedp.Click(chromedp.CSS(`#loginSubmit`)),
		chromedp.WaitVisible(chromedp.CSS(`#jobs tbody button.job-name`)),
	)
	do("read the version", poll(`document.getElementById('footer-version').textContent !== ''`))
	do("create a job",
		chromedp.Click(chromedp.CSS(`#btn-form`)),
		chromedp.SendKeys(chromedp.CSS(`#jobName`), job),
		chromedp.SendKeys(chromedp.CSS(`#jobSchedule`), "@hourly"),
		chromedp.SendKeys(chromedp.CSS(`#jobCommand`), "echo old"),
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		confirmed("created"),
	)
	do("run it", chromedp.Click(chromedp.CSS(`#btn-jobs`)), action("run"), confirmed("started"))
	do("read its history", action("history"),
		poll(`document.querySelector('#history tbody').dataset.job === '`+job+`'`),
		// While the history is open, the job list request brings it along.
		chromedp.Evaluate[chromedp.Void](`void refresh().then(() => { globalThis.refreshed = true; })`),
		poll(`globalThis.refreshed === true`),
		chromedp.Evaluate[chromedp.Void](`document.getElementById('historyModal').close()`))
	do("pause it", action("disable"), confirmed("paused"))
	do("resume it", action("enable"), confirmed("resumed"))
	do("update it", action("edit"),
		chromedp.WaitVisible(chromedp.CSS(`#jobCommand`)),
		chromedp.SendKeys(chromedp.CSS(`#jobCommand`), " and new"),
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
		confirmed("updated"),
	)
	do("delete it", chromedp.Click(chromedp.CSS(`#btn-jobs`)), action("delete"),
		chromedp.Click(chromedp.CSS(`#confirmOk`)), confirmed("deleted"))
	do("sign out",
		chromedp.Evaluate[chromedp.Void](`globalThis.beforeLogout = true`),
		chromedp.Click(chromedp.CSS(`#logoutBtn`)),
	)
	waitForLoginAfterReload(ctx, t, `#jobs tbody tr`)

	mu.Lock()
	defer mu.Unlock()
	if len(outside) > 0 {
		t.Errorf("requests outside of %s/: %q", prefix, outside)
	}
	// The steps above are only a proof for the requests that they cause.
	for _, path := range []string{
		"/", "/app.js", "/health", "/api/auth/status", "/api/csrf-token", "/api/login", "/api/logout",
		"/api/dashboard", "/api/dashboard?history", "/api/jobs/" + job + "/history", "/api/jobs/create", "/api/jobs/update",
		"/api/jobs/run", "/api/jobs/disable", "/api/jobs/enable", "/api/jobs/delete",
	} {
		if !slices.Contains(inside, path) {
			t.Errorf("the test caused no request for %s", path)
		}
	}
}
