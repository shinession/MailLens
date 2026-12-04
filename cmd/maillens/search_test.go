package main

import "testing"

func TestThePageLineOfTheCommandLineSaysWhereThePageIs(t *testing.T) {
	cases := []struct {
		total     int64
		truncated bool
		size      int
		page      int
		want      string
	}{
		{1234, false, 50, 2, "page 2 of 25, 1,234 found"},
		{1250, false, 50, 25, "page 25 of 25, 1,250 found"},
		{1251, false, 50, 1, "page 1 of 26, 1,251 found"},
		{7, false, 3, 3, "page 3 of 3, 7 found"},
		{7, false, 20, 1, "page 1 of 1, 7 found"},
		{5000, true, 20, 1, "page 1 of 250, 5,000+ found"}, // a ranking of the newest matches only
	}
	for _, c := range cases {
		if got := pageLine(c.total, c.truncated, c.size, c.page); got != c.want {
			t.Errorf("%d found, %d to a page, page %d: %q, want %q", c.total, c.size, c.page, got, c.want)
		}
	}
}
