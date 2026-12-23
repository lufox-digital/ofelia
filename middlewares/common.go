// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package middlewares

import (
	"encoding/json"
	"reflect"

	"github.com/netresearch/ofelia/core"
)

// IsEmpty reports whether i — which must be a non-nil pointer — points at the
// zero value of its type. The middleware constructors (NewSlack, NewMail,
// NewSave, NewOverlap) use it to tell "the operator configured this" from "the
// config struct was never filled in" and return a nil middleware for the
// latter.
//
// The comparison is reflect.DeepEqual against a freshly allocated zero value,
// so unexported fields are taken into account and a field explicitly set to
// its zero value still counts as empty. Panics if i is nil or not a pointer.
func IsEmpty(i any) bool {
	t := reflect.TypeOf(i).Elem()
	e := reflect.New(t).Interface()

	return reflect.DeepEqual(i, e)
}

// encodeRun returns the job and its execution as JSON. A job with a read lock
// has settings that a reload changes while it runs, and is read under it.
func encodeRun(ctx *core.Context) []byte {
	if l, ok := ctx.Job.(interface {
		RLock()
		RUnlock()
	}); ok {
		l.RLock()
		defer l.RUnlock()
	}
	js, _ := json.MarshalIndent(map[string]any{
		notificationVarJob:       ctx.Job,
		notificationVarExecution: ctx.Execution,
	}, "", "  ")
	return js
}

// boolVal safely dereferences a *bool, returning false when nil.
func boolVal(b *bool) bool {
	if b == nil {
		return false
	}
	return *b
}
