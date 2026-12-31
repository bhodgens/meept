package main

import (
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/setup"
)

func TestSetupStatusOKMatchesAPICompleteness(t *testing.T) {
	warnOnly := &setup.VerifyResult{Checks: []setup.Check{
		{Name: "state", Warn: true, Detail: "setup has not been applied"},
		{Name: "runtime", Warn: true, Detail: "local runtime status unavailable"},
	}}
	failing := &setup.VerifyResult{Checks: []setup.Check{
		{Name: "models_config", Detail: "unreadable"},
	}}

	if setupStatusOK(&setup.State{}, warnOnly) {
		t.Fatal("fresh unapplied state with warn-only checks reported ok=true; API complete is false")
	}
	applied := &setup.State{UpdatedAt: time.Now().UTC()}
	if !setupStatusOK(applied, warnOnly) {
		t.Fatal("applied state with warn-only checks reported ok=false")
	}
	completeFlag := &setup.State{Complete: true}
	if !setupStatusOK(completeFlag, warnOnly) {
		t.Fatal("API-runner complete=true state reported ok=false")
	}
	if setupStatusOK(applied, failing) {
		t.Fatal("failing non-warn check reported ok=true")
	}
	if setupStatusOK(nil, warnOnly) {
		t.Fatal("nil state reported ok=true")
	}
}
