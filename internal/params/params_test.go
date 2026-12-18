package params

import (
	"errors"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	tests := []struct {
		name string
		def  Definition
		err  string // substring; empty means valid
	}{
		{"plain string", Definition{Name: "A", Type: TypeString}, ""},
		{"lower-case name", Definition{Name: "a", Type: TypeString}, "upper-case"},
		{"reserved name", Definition{Name: "PROJDIR", Type: TypeString}, "cannot be used"},
		{"reserved prefix", Definition{Name: "ADMINGUI_X", Type: TypeString}, "reserved for admingui"},
		{"path is reserved", Definition{Name: "PATH", Type: TypeString}, "cannot be used"},
		{"unknown type", Definition{Name: "A", Type: "date"}, `unknown type "date"`},
		{"bad pattern", Definition{Name: "A", Type: TypeString, Pattern: "("}, "pattern"},
		{"default matches pattern", Definition{Name: "A", Type: TypeString, Pattern: `^\d{4}-\d{2}$`, Default: "2026-11", HasDefault: true}, ""},
		{"default violates pattern", Definition{Name: "A", Type: TypeString, Pattern: `^\d+$`, Default: "x", HasDefault: true}, "default"},
		{"int default", Definition{Name: "N", Type: TypeInt, Default: "12", HasDefault: true}, ""},
		{"bad int default", Definition{Name: "N", Type: TypeInt, Default: "1.5", HasDefault: true}, "whole number"},
		{"bool with pattern", Definition{Name: "B", Type: TypeBool, Pattern: "x"}, "pattern"},
		{"choice", Definition{Name: "C", Type: TypeChoice, Choices: []string{"a", "b"}, Default: "b", HasDefault: true}, ""},
		{"choice without choices", Definition{Name: "C", Type: TypeChoice}, "needs choices"},
		{"duplicate choice", Definition{Name: "C", Type: TypeChoice, Choices: []string{"a", "a"}}, "twice"},
		{"default not a choice", Definition{Name: "C", Type: TypeChoice, Choices: []string{"a"}, Default: "z", HasDefault: true}, "not one of"},
		{"choices on string", Definition{Name: "A", Type: TypeString, Choices: []string{"a"}}, "only allowed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := Check(tc.def)
			switch {
			case tc.err == "" && err != nil:
				t.Errorf("unexpected error: %v", err)
			case tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)):
				t.Errorf("error = %v, want it to contain %q", err, tc.err)
			}
		})
	}
}

func TestResolve(t *testing.T) {
	defs := []Definition{
		{Name: "MONTH", Type: TypeString, Required: true, Pattern: `^\d{4}-\d{2}$`, Default: "2026-11", HasDefault: true},
		{Name: "ENVIRONMENT", Type: TypeChoice, Choices: []string{"test", "production"}, Default: "test", HasDefault: true},
		{Name: "DRY_RUN", Type: TypeBool, Default: "false", HasDefault: true},
		{Name: "TOKEN", Type: TypeSecret},
	}
	got, err := Resolve(defs, map[string]string{"ENVIRONMENT": "production", "TOKEN": "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	want := []Value{{"MONTH", "2026-11", false}, {"ENVIRONMENT", "production", false}, {"DRY_RUN", "false", false}, {"TOKEN", "s3cret", true}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}

	_, err = Resolve(defs, map[string]string{"MONTH": "", "DRY_RUN": "yes", "EXTRA": "x"})
	var ve *ValueError
	if !errors.As(err, &ve) {
		t.Fatalf("want ValueError, got %v", err)
	}
	for _, name := range []string{"MONTH", "DRY_RUN", "EXTRA"} {
		if ve.Problems[name] == "" {
			t.Errorf("no problem reported for %s: %v", name, ve)
		}
	}
	if len(ve.Problems) != 3 {
		t.Errorf("problems = %v", ve.Problems)
	}
}

func TestSecretsAreNotEchoed(t *testing.T) {
	d := Definition{Name: "TOKEN", Type: TypeSecret, Pattern: `^tok_`}
	err := Validate(d, "hunter2")
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("error = %v; must not contain the secret", err)
	}
}

func TestRegistry(t *testing.T) {
	ids := strings.Join(TypeIDs(), ",")
	if ids != "bool,choice,int,path,secret,string" {
		t.Errorf("TypeIDs = %s", ids)
	}
	defer func() {
		if recover() == nil {
			t.Error("registering a duplicate type should panic")
		}
	}()
	Register(stringType{TypeString})
}
