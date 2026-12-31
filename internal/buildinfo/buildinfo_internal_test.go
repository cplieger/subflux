package buildinfo

import "testing"

func TestVersionPrefersStampedTag(t *testing.T) {
	t.Setenv("BUILD_VERSION", "")
	prev := stamped
	t.Cleanup(func() { stamped = prev })
	stamped = ""
	unstamped := Version()
	if unstamped == "" {
		t.Error("an unstamped build has an empty version")
	}
	stamped = "v9.8.7"
	if got := Version(); got != "v9.8.7" {
		t.Errorf("Version() = %q, want the stamped v9.8.7", got)
	}
	t.Setenv("BUILD_VERSION", "v9.9.0")
	if got := Version(); got != "v9.9.0" {
		t.Errorf("Version() = %q, want v9.9.0, which the image says", got)
	}
}
