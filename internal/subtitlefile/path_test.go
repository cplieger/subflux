package subtitlefile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBrazilianPortugueseIsNamedAsPlexReadsIt(t *testing.T) {
	t.Parallel()
	pb := Tags{Lang: "pb", Forced: true}
	if got := Path("/m/Movie.mkv", pb); got != "/m/Movie.pt-BR.forced.srt" {
		t.Errorf("Path = %q", got)
	}
	if got := ManualPath("/m/Movie.mkv", 2, Tags{Lang: "pb"}); got != "/m/Movie.pt-BR.2.srt" || ManualOrdinal(got) != 2 {
		t.Errorf("ManualPath = %q with the number %d", got, ManualOrdinal(got))
	}
	if got := Path("/m/Movie.mkv", Tags{Lang: "pt"}); got != "/m/Movie.pt.srt" {
		t.Errorf("Portuguese: %q", got)
	}
}

// TestAutoPathKeepsAnOldName: a file from before 0.9.4 is replaced where it lies, also
// where somebody else's has the new name.
func TestAutoPathKeepsAnOldName(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	video, pb := filepath.Join(dir, "Movie.mkv"), Tags{Lang: "pb"}
	older, newer := filepath.Join(dir, "Movie.pb.srt"), filepath.Join(dir, "Movie.pt-BR.srt")
	for _, step := range []struct{ make, want string }{{"", newer}, {newer, newer}, {older, older}} {
		if step.make != "" {
			if err := os.WriteFile(step.make, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if got := AutoPath(video, pb); got != step.want {
			t.Errorf("with %q made: %q, want %q", filepath.Base(step.make), got, step.want)
		}
	}
	if got := AutoPath(video, Tags{Lang: "fr", HearingImpaired: true}); got != filepath.Join(dir, "Movie.fr.hi.srt") {
		t.Errorf("French: %q", got)
	}
}
