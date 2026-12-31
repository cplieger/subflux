package turn_test

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/turn"
)

func TestLoop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l turn.Loop
		time.Sleep(time.Hour)
		if l.Late() {
			t.Error("a loop that has not begun is late")
		}
		l.Next(time.Minute)
		if time.Sleep(time.Minute); l.Late() {
			t.Error("late at its very time")
		}
		if time.Sleep(time.Second); !l.Late() {
			t.Error("not late a second after its time")
		}
		if l.Next(time.Minute); l.Late() {
			t.Error("late although it has turned again")
		}
		l.Rest()
		if time.Sleep(time.Hour); l.Late() {
			t.Error("late while it rests")
		}
	})
}
