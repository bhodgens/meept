//go:build gate_pending

package strictjson_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/bhodgens/meept/internal/strictjson"
)

func TestStrictjson_Modes(t *testing.T) {
	type doc struct {
		A int `json:"a"`
	}
	in := []byte(`{"a":1,"extra":true}`)
	t.Run("lenient", func(t *testing.T) {
		var d doc
		unknown, err := strictjson.Decode(in, &d, strictjson.Lenient)
		if err != nil || unknown != nil || d.A != 1 {
			t.Fatalf("got d=%+v unknown=%v err=%v", d, unknown, err)
		}
	})
	t.Run("warn", func(t *testing.T) {
		var d doc
		unknown, err := strictjson.Decode(in, &d, strictjson.Warn)
		if err != nil || len(unknown) != 1 || unknown[0] != "extra" || d.A != 1 {
			t.Fatalf("got d=%+v unknown=%v err=%v", d, unknown, err)
		}
	})
	t.Run("strict", func(t *testing.T) {
		var d doc
		_, err := strictjson.Decode(in, &d, strictjson.Strict)
		var uf *strictjson.UnknownFieldsError
		if !errors.As(err, &uf) || len(uf.Fields) != 1 || uf.Fields[0] != "extra" {
			t.Fatalf("want UnknownFieldsError[extra], got %v", err)
		}
		if d.A != 0 {
			t.Fatalf("strict decode must not partially apply: %+v", d)
		}
	})
}

func TestStrictjson_PolicyEnv(t *testing.T) {
	cases := []struct {
		env  string
		want strictjson.Mode
	}{
		{"", strictjson.Warn},
		{"off", strictjson.Lenient},
		{"warn", strictjson.Warn},
		{"strict", strictjson.Strict},
	}
	for _, c := range cases {
		t.Setenv("MEEPT_STRICT_DECODE", c.env)
		if got := strictjson.Policy("rpc.epistemic"); got != c.want {
			t.Fatalf("env %q: got %v want %v", c.env, got, c.want)
		}
	}
}
