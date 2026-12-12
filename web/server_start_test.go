// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package web_test

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/netresearch/ofelia/core"
	webpkg "github.com/netresearch/ofelia/web"
)

// A taken address is Start's error. Before, Start returned nil and the bind
// failed in the background, so the daemon reported the web UI ready while
// another process answered on its address.
func TestStartReturnsErrorWhenAddressTaken(t *testing.T) {
	t.Parallel()

	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("occupy a port: %v", err)
	}
	defer taken.Close()
	addr := taken.Addr().String()

	srv := withJobBuilder(webpkg.NewServer(addr, core.NewScheduler(stubDiscardLogger()), nil, nil))
	err = srv.Start()
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		t.Fatalf("Start on taken address %s returned nil", addr)
	}
	if !strings.Contains(err.Error(), addr) {
		t.Errorf("Start error = %q, want it to name the address %s", err, addr)
	}
}

// A free address is bound by the time Start returns, and the server answers.
func TestStartServesOnFreeAddress(t *testing.T) {
	t.Parallel()

	// The port is free when reserved; another process may take it before
	// Start binds it, which Start now reports, so a few attempts are allowed.
	var srv *webpkg.Server
	var addr string
	for range 5 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("reserve a port: %v", err)
		}
		addr = ln.Addr().String()
		_ = ln.Close()
		s := withJobBuilder(webpkg.NewServer(addr, core.NewScheduler(stubDiscardLogger()), nil, nil))
		if err := s.Start(); err == nil {
			srv = s
			break
		}
	}
	if srv == nil {
		t.Fatal("Start failed on five free ports")
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})

	// No wait before the request: the listener is bound when Start returns.
	resp, err := http.Get("http://" + addr + "/api/auth/status")
	if err != nil {
		t.Fatalf("request after Start: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET /api/auth/status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
}

// Listen reports a taken address without serving, so the daemon can find out
// before it starts the scheduler (#1024).
func TestListenReturnsErrorWhenAddressTaken(t *testing.T) {
	t.Parallel()

	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("occupy a port: %v", err)
	}
	defer taken.Close()
	addr := taken.Addr().String()

	srv := withJobBuilder(webpkg.NewServer(addr, core.NewScheduler(stubDiscardLogger()), nil, nil))
	if err := srv.Listen(); err == nil || !strings.Contains(err.Error(), addr) {
		t.Fatalf("Listen on taken address %s = %v, want an error naming it", addr, err)
	}
}

// After Listen the address is held: nothing else can bind it, and Start
// serves on that listener instead of binding again.
func TestListenHoldsAddressUntilStartServes(t *testing.T) {
	t.Parallel()

	srv, addr := listenOnFreeAddress(t)
	if other, err := net.Listen("tcp", addr); err == nil {
		_ = other.Close()
		t.Fatalf("%s could be bound again after Listen", addr)
	}
	if err := srv.Start(); err != nil {
		t.Fatalf("Start after Listen: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})

	resp, err := http.Get("http://" + addr + "/api/auth/status")
	if err != nil {
		t.Fatalf("request after Start: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET /api/auth/status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
}

// Shutdown releases an address that Listen bound and Start never served, so
// a daemon whose startup fails after the bind does not keep the port.
func TestShutdownReleasesUnservedListener(t *testing.T) {
	t.Parallel()

	srv, addr := listenOnFreeAddress(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("%s still held after Shutdown: %v", addr, err)
	}
	_ = ln.Close()
}

// listenOnFreeAddress returns a Server that has bound a free loopback
// address with Listen. The port may be taken between reserving and binding
// it, so a few attempts are allowed.
func listenOnFreeAddress(t *testing.T) (*webpkg.Server, string) {
	t.Helper()
	for range 5 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("reserve a port: %v", err)
		}
		addr := ln.Addr().String()
		_ = ln.Close()
		s := withJobBuilder(webpkg.NewServer(addr, core.NewScheduler(stubDiscardLogger()), nil, nil))
		if err := s.Listen(); err == nil {
			return s, addr
		}
	}
	t.Fatal("Listen failed on five free ports")
	return nil, ""
}
