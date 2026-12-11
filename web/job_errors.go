// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package web

import (
	"errors"
	"net/http"

	cron "github.com/netresearch/go-cron"

	"github.com/netresearch/ofelia/core"
)

// headerErrorField names the request field a 400 is about ("name" or
// "schedule"), so a form can mark that field instead of showing a generic
// notice. Additive: the body stays the plain-text message docs/API.md
// describes.
const headerErrorField = "X-Error-Field"

// Job request fields an error can point at.
const (
	fieldName     = "name"
	fieldSchedule = "schedule"
)

// writeFieldError answers 400 with msg and names the field it concerns.
func writeFieldError(w http.ResponseWriter, msg, field string) {
	w.Header().Set(headerErrorField, field)
	http.Error(w, msg, http.StatusBadRequest)
}

// refuseSchedule answers 400 and returns true when the scheduler would
// refuse schedule. The message is the parser's own description of the
// submitted schedule: it is about the caller's input, unlike the other
// errors AddJob can return, which stay in the log (ba1cfcd).
func (s *Server) refuseSchedule(w http.ResponseWriter, schedule string) bool {
	// ValidateSchedule records no refusal: the request is rejected, and
	// nothing configured is unscheduled.
	err := s.scheduler.ValidateSchedule(schedule)
	if err == nil {
		return false
	}
	msg := "schedule must not be empty"
	if !errors.Is(err, core.ErrEmptySchedule) {
		cause := err
		if inner := errors.Unwrap(err); inner != nil {
			cause = inner // drop ValidateSchedule's "check job:" prefix
		}
		msg = "invalid schedule: " + cause.Error()
	}
	writeFieldError(w, msg, fieldSchedule)
	return true
}

// writeJobAddError answers a failed scheduler add or update: 400 naming the
// name field when the name is taken, otherwise fallback with
// fallbackStatus.
func writeJobAddError(w http.ResponseWriter, err error, fallback string, fallbackStatus int) {
	if errors.Is(err, cron.ErrDuplicateName) {
		writeFieldError(w, "a job with this name already exists", fieldName)
		return
	}
	http.Error(w, fallback, fallbackStatus)
}
