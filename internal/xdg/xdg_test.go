package xdg

import "testing"

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestResolveFrom(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want Dirs
	}{
		{
			name: "defaults",
			env:  map[string]string{"HOME": "/home/u"},
			want: Dirs{
				Home:   "/home/u",
				Config: "/home/u/.config/admingui",
				Cache:  "/home/u/.cache/admingui",
				State:  "/home/u/.local/state/admingui",
			},
		},
		{
			name: "xdg overrides",
			env: map[string]string{
				"HOME":            "/home/u",
				"XDG_CONFIG_HOME": "/cfg",
				"XDG_CACHE_HOME":  "/cache",
				"XDG_STATE_HOME":  "/state",
			},
			want: Dirs{Home: "/home/u", Config: "/cfg/admingui", Cache: "/cache/admingui", State: "/state/admingui"},
		},
		{
			name: "relative xdg ignored",
			env:  map[string]string{"HOME": "/home/u", "XDG_CACHE_HOME": "rel/cache"},
			want: Dirs{
				Home:   "/home/u",
				Config: "/home/u/.config/admingui",
				Cache:  "/home/u/.cache/admingui",
				State:  "/home/u/.local/state/admingui",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ResolveFrom(env(tt.env))
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestResolveFromNoHome(t *testing.T) {
	if _, err := ResolveFrom(env(nil)); err == nil {
		t.Fatal("expected error when HOME is unset")
	}
}

func TestPaths(t *testing.T) {
	d, _ := ResolveFrom(env(map[string]string{"HOME": "/h"}))
	if got := d.DatabasePath(); got != "/h/.local/state/admingui/admingui.db" {
		t.Errorf("DatabasePath = %s", got)
	}
	if got := d.GlobalConfigPath(); got != "/h/.config/admingui/config.yaml" {
		t.Errorf("GlobalConfigPath = %s", got)
	}
}
