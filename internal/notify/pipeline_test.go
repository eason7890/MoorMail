package notify

import (
	"testing"
	"time"
)

func TestInQuietCrossMidnight(t *testing.T) {
	day := func(h, m int) time.Time { return time.Date(2026, 1, 1, h, m, 0, 0, time.Local) }
	cases := []struct {
		h, m int
		want bool
	}{
		{23, 30, true}, {0, 30, true}, {6, 59, true}, {7, 0, false}, {12, 0, false}, {22, 59, false},
	}
	for _, c := range cases {
		if got := InQuiet(day(c.h, c.m), "23:00", "07:00"); got != c.want {
			t.Errorf("InQuiet(%02d:%02d)=%v want %v", c.h, c.m, got, c.want)
		}
	}
	// 同日时段
	if !InQuiet(day(10, 0), "09:00", "17:00") {
		t.Error("10:00 should be quiet")
	}
	if InQuiet(day(8, 0), "09:00", "17:00") {
		t.Error("08:00 should not be quiet")
	}
}
