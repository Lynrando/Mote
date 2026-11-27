package model_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/model"
)

func TestTagOptionIDDeterministic(t *testing.T) {
	id1, err := model.TagOptionID("  GoLang ")
	if err != nil {
		t.Fatalf("TagOptionID: %v", err)
	}
	id2, err := model.TagOptionID("golang")
	if err != nil {
		t.Fatalf("TagOptionID: %v", err)
	}
	if id1 != id2 {
		t.Fatalf("expected deterministic UUIDv5, got %s vs %s", id1, id2)
	}
	if len(id1) != 36 || id1[14] != '5' {
		t.Fatalf("expected RFC 4122 UUIDv5, got %s", id1)
	}
}

func TestNewUUIDv7(t *testing.T) {
	u1 := model.NewUUIDv7()
	u2 := model.NewUUIDv7()
	if len(u1) != 36 || u1[14] != '7' {
		t.Fatalf("expected UUIDv7, got %s", u1)
	}
	if u1 == u2 {
		t.Fatalf("expected unique UUIDv7 values, got duplicate %s", u1)
	}
}

func TestFlexBoolJSON(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{`true`, true},
		{`1`, true},
		{`false`, false},
		{`0`, false},
		{`null`, false},
	}
	for _, tc := range cases {
		var b model.FlexBool
		if err := json.Unmarshal([]byte(tc.in), &b); err != nil {
			t.Fatalf("Unmarshal(%s): %v", tc.in, err)
		}
		if bool(b) != tc.want {
			t.Fatalf("Unmarshal(%s) = %v, want %v", tc.in, b, tc.want)
		}
		out, err := json.Marshal(b)
		if err != nil {
			t.Fatalf("Marshal: %v", err)
		}
		if tc.want && string(out) != "true" {
			t.Fatalf("Marshal(true) = %s", out)
		}
		if !tc.want && string(out) != "false" {
			t.Fatalf("Marshal(false) = %s", out)
		}
	}
	if model.NormalizeTagLabel("  Hello-World  ") != strings.ToLower("hello-world") {
		t.Fatal("NormalizeTagLabel mismatch")
	}
}
