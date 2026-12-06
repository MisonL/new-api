package channel_routing_setting

import (
	"testing"
)

func TestResolveRoutingModePrecedence(t *testing.T) {
	users := map[string]string{"42": ModeTraditional, "77": ModeScope}
	groups := map[string]string{"vip": ModeScope, "legacy": ModeTraditional}

	cases := []struct {
		name       string
		defaultVal string
		userID     int
		group      string
		want       string
	}{
		{"user override beats group", ModeTraditional, 42, "vip", ModeTraditional},
		{"user override beats default", ModeTraditional, 77, "", ModeScope},
		{"group override when no user match", ModeTraditional, 7, "vip", ModeScope},
		{"group override traditional", ModeScope, 7, "legacy", ModeTraditional},
		{"default when nothing matches", ModeScope, 7, "other", ModeScope},
		{"empty default falls back to caller", "", 7, "other", ""},
		{"group name is trimmed", ModeScope, 7, "  vip  ", ModeScope},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveRoutingMode(tc.defaultVal, users, groups, tc.userID, tc.group)
			if got != tc.want {
				t.Fatalf("resolveRoutingMode() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNormalizeDefaultMode(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"scope", ModeScope, false},
		{" Traditional ", ModeTraditional, false},
		{"", "", false},
		{"v2", "", true},
	}
	for _, tc := range cases {
		got, err := NormalizeValue("default_mode", tc.in)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("NormalizeValue(%q) expected error", tc.in)
			}
			continue
		}
		if err != nil {
			t.Fatalf("NormalizeValue(%q) unexpected error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("NormalizeValue(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestNormalizeOverrideMaps(t *testing.T) {
	got, err := NormalizeValue("group_modes", ` {"vip":"Scope","legacy":"traditional"} `)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	parsed := parseOverrideMap(got)
	if parsed["vip"] != ModeScope || parsed["legacy"] != ModeTraditional {
		t.Fatalf("canonical map lost data: %v", parsed)
	}

	if _, err := NormalizeValue("group_modes", `{"vip":"v2"}`); err == nil {
		t.Fatal("expected invalid mode error")
	}
	if _, err := NormalizeValue("group_modes", `not-json`); err == nil {
		t.Fatal("expected JSON error")
	}
	if _, err := NormalizeValue("user_modes", `{"abc":"scope"}`); err == nil {
		t.Fatal("expected invalid user id error")
	}
	canonical, err := NormalizeValue("user_modes", `{"42":"Scope"}`)
	if err != nil {
		t.Fatalf("uppercase mode should canonicalize, got error: %v", err)
	}
	if parseOverrideMap(canonical)["42"] != ModeScope {
		t.Fatalf("mode was not lowercased: %s", canonical)
	}
}

func TestOverridePresenceHelpers(t *testing.T) {
	users := map[string]string{"42": ModeTraditional}
	groups := map[string]string{"vip": ModeScope}
	if !containsMode(users, ModeTraditional) {
		t.Fatal("expected traditional override")
	}
	if !containsMode(groups, ModeScope) {
		t.Fatal("expected scope override")
	}
	if containsMode(map[string]string{}, ModeScope) {
		t.Fatal("empty map must not match")
	}
}
