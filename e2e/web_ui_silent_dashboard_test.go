//go:build e2e && unix

// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package e2e

import (
	"context"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestE2E_WebUI_SilentDashboard covers a server that accepts the requests for
// the job list and never answers them. A browser opens at most six
// connections to a server, and the page asks every 5 seconds: without a time
// limit these requests take all connections, and a save gets no answer
// either.
func TestE2E_WebUI_SilentDashboard(t *testing.T) {
	t.Parallel()

	browserPath := chromeExecutable()
	if browserPath == "" {
		t.Skip("no Chrome/Chromium executable found; skipping browser-driven UI test")
	}

	addr := reserveLoopbackAddr(t)
	configPath := writeConfig(t, `[global]
  log-level = info

[job-local "e2e-silent-seed"]
  schedule = @hourly
  command = echo seed
`)
	daemon := startDaemon(t, configPath, "--enable-web", "--web-address="+addr)
	t.Cleanup(func() { daemon.shutdown(t, 15*time.Second) })

	// Between the browser and the daemon: while silent is set, a request for
	// the job list gets no answer. Those that the page gives up are counted.
	// While slow is set, the answer begins at once, and its body comes after
	// 25 seconds.
	var silent, slow atomic.Bool
	var givenUp atomic.Int32
	proxy := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: addr})
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if silent.Load() && r.URL.Path == "/api/dashboard" {
			<-r.Context().Done()
			givenUp.Add(1)
			return
		}
		if slow.Load() && r.URL.Path == "/api/dashboard" {
			answer := httptest.NewRecorder()
			proxy.ServeHTTP(answer, r)
			maps.Copy(w.Header(), answer.Header())
			w.WriteHeader(answer.Code)
			_ = http.NewResponseController(w).Flush()
			select {
			case <-time.After(25 * time.Second):
				_, _ = w.Write(answer.Body.Bytes())
			case <-r.Context().Done():
			}
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)

	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(),
		append(chromedp.DefaultExecAllocatorOptions[:], chromedp.ExecPath(browserPath))...)
	t.Cleanup(cancelAlloc)
	browserCtx, cancelBrowser := chromedp.NewContext(allocCtx)
	t.Cleanup(cancelBrowser)
	ctx, cancelTimeout := context.WithTimeout(browserCtx, 240*time.Second)
	t.Cleanup(cancelTimeout)

	waitFor := func(what, expr string, d time.Duration) {
		t.Helper()
		if err := chromedp.Do(ctx, chromedp.Poll[chromedp.Void](expr, chromedp.WithPollingTimeout(d))); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}

	err := chromedp.Do(ctx,
		chromedp.Navigate(front.URL+"/"),
		chromedp.WaitVisible(chromedp.CSS(`#jobs tbody button.job-name`)),
	)
	if err != nil {
		t.Fatalf("load the UI: %v", err)
	}
	silent.Store(true)

	for deadline := time.Now().Add(60 * time.Second); givenUp.Load() == 0; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the page gave up no request for the job list in 60s: each one holds a connection")
		}
	}
	waitFor("the banner is shown", `!document.getElementById('connBanner').hidden`, 30*time.Second)
	banner, err := chromedp.Run(ctx, chromedp.Evaluate[string](`document.getElementById('connBanner').textContent`))
	if err != nil {
		t.Fatalf("read the banner: %v", err)
	}
	if !strings.Contains(banner, "The dashboard is not updating") || !strings.Contains(banner, "no answer within") {
		t.Errorf("banner while the job list gets no answer = %q, want it to say that the dashboard is not updating and why", banner)
	}

	err = chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`#btn-form`)),
		chromedp.SendKeys(chromedp.CSS(`#jobName`), "e2e-silent-new"),
		chromedp.SendKeys(chromedp.CSS(`#jobSchedule`), "@hourly"),
		chromedp.SendKeys(chromedp.CSS(`#jobCommand`), "echo new"),
		chromedp.Click(chromedp.CSS(`#formSubmitBtn`)),
	)
	if err != nil {
		t.Fatalf("save a job: %v", err)
	}
	waitFor("the save is confirmed", `document.getElementById('liveStatus').textContent === 'Job "e2e-silent-new" created.'`, 10*time.Second)

	// An answer that has begun is not given up, however long its body takes.
	slow.Store(true)
	silent.Store(false)
	// It takes up to 20 seconds for the last silent request, 25 for the body
	// and 5 until the next request.
	waitFor("the banner goes away", `document.getElementById('connBanner').hidden`, 100*time.Second)
	waitFor("the new job is in the list", `!!document.querySelector('#jobs tbody button[data-job="e2e-silent-new"]')`, 10*time.Second)
}
