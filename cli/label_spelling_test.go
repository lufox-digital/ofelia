// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package cli

import (
	"log/slog"
	"maps"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/netresearch/ofelia/core/domain"
)

// optionSpellings are the forms in which the reader takes an option name.
var optionSpellings = map[string]func(string) string{
	"upper case":    strings.ToUpper,
	"underscores":   func(name string) string { return strings.ReplaceAll(name, "-", "_") },
	"hyphens":       func(name string) string { return strings.ReplaceAll(name, "_", "-") },
	"no separators": func(name string) string { return strings.NewReplacer("-", "", "_", "").Replace(name) },
}

// labelValueFor returns a value that fits an option of type t. A string or a
// list has the form of a host path, which the check of host settings looks for.
func labelValueFor(t reflect.Type) string {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch {
	case t == reflect.TypeFor[time.Duration]():
		return "10s"
	case t.Kind() == reflect.Bool:
		return "true"
	case t.Kind() == reflect.Slice:
		return `["/a:/b","/c:/d"]`
	case t.Kind() == reflect.String:
		return "/a:/b"
	default:
		return "3"
	}
}

// Each option of each job type has the same effect in every spelling that the
// reader takes, whether jobs with host settings are allowed or not. A step that
// compares the name of an option in a narrower way fails here, also for an
// option that is added later.
func TestLabels_EveryOptionInEverySpelling(t *testing.T) {
	t.Parallel()

	for jobType, config := range map[string]any{
		jobExec: ExecJobConfig{}, jobRun: RunJobConfig{}, jobLocal: LocalJobConfig{}, jobServiceRun: RunServiceConfig{}, jobCompose: ComposeJobConfig{},
	} {
		for option, typ := range optionTypes(reflect.TypeOf(config)) {
			for spelling, spell := range optionSpellings {
				if spell(option) == option {
					continue
				}
				for _, allowed := range []bool{true, false} {
					read := func(name string) any {
						c := NewConfig(slog.New(slog.DiscardHandler))
						c.Global.AllowHostJobsFromLabels = allowed
						labels := map[string]string{requiredLabel: "true", serviceLabel: "true"}
						labels["ofelia."+jobType+".x."+name] = labelValueFor(typ)
						containers := []DockerContainerInfo{{Name: "web", State: domain.ContainerState{Running: true}, Labels: labels}}
						if jobType == jobRun {
							delete(labels, serviceLabel) // the name of the container is added then
						}
						err := c.buildFromDockerContainers(containers)
						return []any{err, c.ExecJobs, c.RunJobs, c.LocalJobs, c.ServiceJobs, c.ComposeJobs}
					}
					if allowed {
						assert.NotEqual(t, read("no-such-option"), read(option), "%s, option %s has no effect", jobType, option)
					}
					assert.Equal(t, read(option), read(spell(option)), "%s, option %s, %s, allowed %v", jobType, option, spelling, allowed)
				}
			}
		}
	}
}

// optionTypes returns the options of a job type with the type of their fields.
func optionTypes(t reflect.Type) map[string]reflect.Type {
	types := make(map[string]reflect.Type)
	for field := range t.Fields() {
		if !field.IsExported() {
			continue
		}
		if name := mapstructureKeyForField(field); name != "" {
			types[name] = field.Type
		} else if field.Anonymous || hasSquashTag(field) {
			maps.Copy(types, optionTypes(field.Type))
		}
	}
	return types
}
