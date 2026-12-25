package invented

import (
	"fmt"
	"strings"
	"time"
)

// Lines is a subtitle in SRT with n lines of word, at times that repeat nowhere.
// late moves all of them.
func Lines(word string, n int, late time.Duration) string {
	var b strings.Builder
	at := 20*time.Second + late
	for i := range n {
		at += time.Duration(2500+(i*i*37)%6100) * time.Millisecond
		end := at + time.Duration(900+(i*53)%1900)*time.Millisecond
		fmt.Fprintf(&b, "%d\n%s --> %s\n%s number %d\n\n", i+1, stamp(at), stamp(end), word, i)
	}
	return b.String()
}

func stamp(d time.Duration) string {
	return fmt.Sprintf("%02d:%02d:%02d,%03d", int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60, d.Milliseconds()%1000)
}
