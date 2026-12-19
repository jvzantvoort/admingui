package secrets

import "testing"

func TestService(t *testing.T) {
	if got, want := service("billing"), "io.github.jvzantvoort.admingui/billing"; got != want {
		t.Fatalf("service = %q, want %q", got, want)
	}
}
