package billing

import (
	"testing"
	"time"
)

func TestNextMonthClamped(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"2027-01-31", "2027-02-28"},
		{"2028-01-31", "2028-02-29"},
		{"2027-03-31", "2027-04-30"},
		{"2027-01-15", "2027-02-15"},
		{"2027-12-31", "2028-01-31"},
	}
	for _, tc := range cases {
		date, _ := time.Parse("2006-01-02", tc.in)
		got := NextMonthClamped(date).Format("2006-01-02")
		if got != tc.want {
			t.Errorf("NextMonthClamped(%s) = %s; want %s", tc.in, got, tc.want)
		}
	}
}
