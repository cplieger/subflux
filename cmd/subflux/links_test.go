package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestBinaryLinksNoRegexp2: regexp2 is the test oracle of arrapi's
// release-name patterns and stays out of the server binary.
func TestBinaryLinksNoRegexp2(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "go", "list", "-deps", "-f", "{{.ImportPath}}", ".")
	cmd.Env = append(os.Environ(), "GOWORK=off")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	for dep := range strings.Lines(string(out)) {
		if strings.Contains(dep, "dlclark/regexp2") {
			t.Errorf("the binary links %s", strings.TrimSpace(dep))
		}
	}
}
