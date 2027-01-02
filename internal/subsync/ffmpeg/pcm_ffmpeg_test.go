//go:build ffmpeg

package ffmpeg

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestPCMCountsFromTheVideo: sound that begins three seconds after the picture is three
// seconds of silence first, since a subtitle counts from the beginning of the video.
func TestPCMCountsFromTheVideo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "late.mkv")
	gen := exec.CommandContext(t.Context(), "ffmpeg", "-nostdin", "-v", "error", "-y",
		"-f", "lavfi", "-i", "color=c=black:size=64x36:rate=24", "-itsoffset", "3", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
		"-map", "0:v", "-map", "1:a", "-t", "8", "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", path)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("generate the video: %v: %s", err, out)
	}
	v, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	first, n := -1, 0
	err = Runner{}.PCM(bounded(t, time.Minute), v, 0, 10_000, func(f []int16) error {
		for _, s := range f {
			if first < 0 && (s > 500 || s < -500) {
				first = n
			}
		}
		n++
		return nil
	})
	if at := time.Duration(first) * 10 * time.Millisecond; err != nil || at < 2900*time.Millisecond || at > 3100*time.Millisecond {
		t.Errorf("the sound begins at %v of %d frames, %v; want it at 3 s", at, n, err)
	}
}
