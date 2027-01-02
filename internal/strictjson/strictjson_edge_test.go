package strictjson_test

import (
	"errors"
	"testing"

	"github.com/bhodgens/meept/internal/strictjson"
)

func TestStrictjson_WarnNestedUnknownNotReported(t *testing.T) {
	type inner struct {
		B int `json:"b"`
	}
	type doc struct {
		A     int   `json:"a"`
		Inner inner `json:"inner"`
	}
	in := []byte(`{"a":1,"inner":{"b":2,"deep_extra":true}}`)
	var d doc
	unknown, err := strictjson.Decode(in, &d, strictjson.Warn)
	if err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if unknown != nil {
		t.Fatalf("warn must report top-level keys only, got %v", unknown)
	}
	if d.A != 1 || d.Inner.B != 2 {
		t.Fatalf("decode did not apply: %+v", d)
	}
}

func TestStrictjson_StrictFirstUnknownOnly(t *testing.T) {
	type doc struct {
		A int `json:"a"`
	}
	in := []byte(`{"a":1,"beta":1,"alpha":2}`)
	var d doc
	_, err := strictjson.Decode(in, &d, strictjson.Strict)
	var uf *strictjson.UnknownFieldsError
	if !errors.As(err, &uf) {
		t.Fatalf("want *UnknownFieldsError, got %v", err)
	}
	if len(uf.Fields) != 1 || uf.Fields[0] != "beta" {
		t.Fatalf("want single first unknown [beta], got %v", uf.Fields)
	}
	if d.A != 0 {
		t.Fatalf("strict decode must not apply on error: %+v", d)
	}
	if got := uf.Error(); got != "unknown fields: beta" {
		t.Fatalf("unexpected Error() text: %q", got)
	}
}

func TestStrictjson_EmbeddedAndDashFields(t *testing.T) {
	type base struct {
		ID int `json:"id"`
	}
	type doc struct {
		base
		A       int `json:"a"`
		Ignored int `json:"-"`
	}
	in := []byte(`{"id":7,"a":1,"ignored":9}`)
	var d doc
	unknown, err := strictjson.Decode(in, &d, strictjson.Warn)
	if err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if len(unknown) != 1 || unknown[0] != "ignored" {
		t.Fatalf("embedded id must be known and json:\"-\" field unknown, got %v", unknown)
	}
	if d.ID != 7 || d.A != 1 {
		t.Fatalf("decode did not apply: %+v", d)
	}
}
