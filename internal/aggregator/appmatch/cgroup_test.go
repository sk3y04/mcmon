package appmatch

import "testing"

func TestAppIDFromUnit(t *testing.T) {
	cases := []struct{ unit, want string }{
		{"app-gnome-org.gnome.Evince@12345.service", "org.gnome.Evince"},
		{"app-org.gnome.Evince-12345.scope", "org.gnome.Evince"},
		{"app-flatpak-org.mozilla.firefox-4242.scope", "org.mozilla.firefox"},
		{"app-gnome-firefox-8191.scope", "firefox"},
		{"dbus-:1.2-org.kde.kdeconnect@0.service", "org.kde.kdeconnect"},
		{`app-org.foo\x2dbar.service`, "org.foo-bar"},
		{"app-org.kde.dolphin@autostart.service", "org.kde.dolphin"},
		{"app-steam@12.service", "steam"},
		{"dbus.service", ""},
		{"user.slice", ""},
		{"session-3.scope", ""},
		{"random-thing.scope", ""},
		{"", ""},
	}
	for _, c := range cases {
		if got := AppIDFromUnit(c.unit); got != c.want {
			t.Errorf("AppIDFromUnit(%q) = %q, want %q", c.unit, got, c.want)
		}
	}
}

func TestLastCgroupComponent(t *testing.T) {
	got := LastCgroupComponent("0::/user.slice/user-1000.slice/user@1000.service/app.slice/app-gnome-foo-1.scope\n")
	if got != "app-gnome-foo-1.scope" {
		t.Fatal(got)
	}
}
