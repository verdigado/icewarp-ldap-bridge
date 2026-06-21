package main

import "testing"

func TestIntrospectDir(t *testing.T) {
	cases := []struct {
		env  string
		want string
	}{
		{"", ""},
		{"0", ""},
		{"false", ""},
		{"no", ""},
		{"OFF", ""},
		{"1", "icewarp-introspect"},
		{"true", "icewarp-introspect"},
		{"Yes", "icewarp-introspect"},
		{"/var/log/icewarp", "/var/log/icewarp"},
		{"./dumps", "./dumps"},
	}
	for _, tc := range cases {
		t.Setenv("INTROSPECT_ICEWARP", tc.env)
		if got := introspectDir(); got != tc.want {
			t.Errorf("INTROSPECT_ICEWARP=%q: got %q, want %q", tc.env, got, tc.want)
		}
	}
}
