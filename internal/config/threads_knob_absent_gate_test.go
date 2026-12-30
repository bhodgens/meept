package config

// Test gate 03-threads-backend-removal/00T (C6: thread subsystem removal).
//
// RED intent: config.SessionConfig still declares ThreadsEnabled
// (json/toml "threads_enabled") and DefaultConfig still sets it. After
// removal the knob is gone from the struct, its tags and the defaults.
//
// Reflection only, so the test compiles both before and after removal.

import (
	"reflect"
	"strings"
	"testing"
)

func TestSessionConfigNoThreadsEnabled(t *testing.T) {
	rt := reflect.TypeOf(SessionConfig{})
	for i := 0; i < rt.NumField(); i++ {
		field := rt.Field(i)
		if field.Name == "ThreadsEnabled" {
			t.Errorf("SessionConfig still declares field %q: the threads config knob must be removed", field.Name)
		}
		for _, tag := range []string{"json", "toml"} {
			name := strings.Split(field.Tag.Get(tag), ",")[0]
			if name == "threads_enabled" {
				t.Errorf("SessionConfig field %q still carries %s tag %q", field.Name, tag, name)
			}
		}
	}

	def := DefaultConfig()
	if def == nil {
		t.Fatal("DefaultConfig() returned nil")
	}
	sv := reflect.ValueOf(def.Session)
	if sv.Kind() == reflect.Pointer {
		sv = sv.Elem()
	}
	if sv.Kind() != reflect.Struct {
		t.Fatalf("DefaultConfig().Session is %s, want struct", sv.Kind())
	}
	if f := sv.FieldByName("ThreadsEnabled"); f.IsValid() {
		t.Errorf("DefaultConfig().Session still sets removed ThreadsEnabled knob (%v)", f.Interface())
	}
}
