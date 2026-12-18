package runner

import (
	"testing"
	"time"
)

func TestNewRunIDFormat(t *testing.T) {
	now := time.UnixMilli(1766066531123)
	id, err := NewRunID(now)
	if err != nil {
		t.Fatal(err)
	}
	s := id.String()
	if len(s) != 36 || s[14] != '7' {
		t.Fatalf("not a v7 uuid: %s", s)
	}
	if v := s[19]; v != '8' && v != '9' && v != 'a' && v != 'b' {
		t.Fatalf("wrong variant: %s", s)
	}
	if !id.Time().Equal(now) {
		t.Errorf("Time() = %v, want %v", id.Time(), now)
	}
	if len(id.TraceID()) != 32 || len(id.Short()) != 8 {
		t.Errorf("bad TraceID/Short: %s %s", id.TraceID(), id.Short())
	}
}

func TestRunIDSortsByTime(t *testing.T) {
	base := time.Now()
	prev, _ := NewRunID(base)
	for i := 1; i < 100; i++ {
		next, _ := NewRunID(base.Add(time.Duration(i) * time.Millisecond))
		if next.String() <= prev.String() {
			t.Fatalf("%s does not sort after %s", next, prev)
		}
		prev = next
	}
}

func TestParseRunIDRoundTrip(t *testing.T) {
	id, _ := NewRunID(time.Now())
	got, err := ParseRunID(id.String())
	if err != nil {
		t.Fatal(err)
	}
	if got != id {
		t.Errorf("round trip: got %s, want %s", got, id)
	}
	for _, bad := range []string{"", "not-a-uuid", "0193f2a8-5c1e-7b3a-9f00-2d1e8a7c4bzz", "0193f2a85c1e7b3a9f002d1e8a7c4b10"} {
		if _, err := ParseRunID(bad); err == nil {
			t.Errorf("ParseRunID(%q): expected error", bad)
		}
	}
}
