// Copyright (c) 2025-2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package web

import (
	"reflect"
	"sort"
	"strings"
	"time"
)

var durationType = reflect.TypeFor[time.Duration]()

// configDurationPaths lists the dotted paths, in the key names
// encoding/json gives them, of every time.Duration value in cfg. JSON
// encodes a Duration as a bare count of nanoseconds, so the UI cannot tell
// 86400000000000 from any other number without this list; with it, the
// Config tab shows 24h0m0s. Job collections are skipped like in stripJobs.
// A path whose field is omitted from the JSON (omitempty) is simply not
// found by the client.
func configDurationPaths(cfg any) []string {
	if cfg == nil {
		return nil
	}
	defer lockConfig(cfg)()
	return configDurationPathsLocked(cfg)
}

// configView returns the config as the dashboard sends it and the paths of
// its durations, both read under one read lock: a webhook a label reload
// removes between two reads would otherwise be in one and not the other.
func configView(cfg any) (stripped any, durations []string) {
	if cfg == nil {
		return nil, nil
	}
	defer lockConfig(cfg)()
	return stripJobsLocked(cfg), configDurationPathsLocked(cfg)
}

// configDurationPathsLocked is configDurationPaths for a caller that holds
// cfg's read lock.
func configDurationPathsLocked(cfg any) []string {
	var out []string
	walkDurations(reflect.ValueOf(cfg), "", &out, true)
	sort.Strings(out)
	return out
}

func walkDurations(v reflect.Value, prefix string, out *[]string, top bool) {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return
		}
		v = v.Elem()
	}
	// Scalars other than Duration and slices carry no paths the Config
	// tab splits into rows.
	if v.Kind() == reflect.Struct {
		walkStructDurations(v, prefix, out, top)
	} else if v.Kind() == reflect.Map && v.Type().Key().Kind() == reflect.String {
		walkMapDurations(v, prefix, out)
	}
}

func walkStructDurations(v reflect.Value, prefix string, out *[]string, top bool) {
	t := v.Type()
	for i := range t.NumField() {
		f := t.Field(i)
		name, embedded, ok := jsonFieldName(f)
		switch {
		case !ok, top && isJobCollection(f.Type):
			// Not in the JSON, or a job collection (see stripJobs).
		case embedded:
			walkDurations(v.Field(i), prefix, out, false)
		case f.Type == durationType:
			*out = append(*out, prefix+name)
		default:
			walkDurations(v.Field(i), prefix+name+".", out, false)
		}
	}
}

func walkMapDurations(v reflect.Value, prefix string, out *[]string) {
	isDuration := v.Type().Elem() == durationType
	for _, k := range v.MapKeys() {
		if isDuration {
			*out = append(*out, prefix+k.String())
		} else {
			walkDurations(v.MapIndex(k), prefix+k.String()+".", out, false)
		}
	}
}

// jsonFieldName returns the key encoding/json uses for f, whether f is an
// embedded struct whose fields encoding/json promotes, and false for a
// field encoding/json skips.
func jsonFieldName(f reflect.StructField) (name string, embedded, ok bool) {
	tag := f.Tag.Get("json")
	if tag == "-" {
		return "", false, false
	}
	name, _, _ = strings.Cut(tag, ",")
	if f.Anonymous && name == "" {
		t := f.Type
		if t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if t.Kind() == reflect.Struct {
			return "", true, true
		}
	}
	if !f.IsExported() {
		return "", false, false
	}
	if name == "" {
		name = f.Name
	}
	return name, false, true
}
