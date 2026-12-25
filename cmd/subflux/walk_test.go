package main

import (
	"os/exec"
	"testing"
)

// TestADay plays a day with the whole app, an invented Radarr and an invented site.
// It takes over a minute.
func TestADay(t *testing.T) {
	if testing.Short() {
		t.Skip("it is long")
	}
	for _, tool := range []string{"bash", "curl", "ffmpeg", "ffprobe", "jq", "python3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("it needs ", tool)
		}
	}
	out, err := exec.CommandContext(t.Context(), "bash", "../../tests/walk.sh").CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Error(err)
	}
}
