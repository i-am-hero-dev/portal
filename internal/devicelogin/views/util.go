package views

import "strconv"

func itoa(n int) string { return strconv.Itoa(n) }

func unixString(n int64) string { return strconv.FormatInt(n, 10) }

// checked reports whether a day length is the selected one (default 7).
func daySelected(selected, d int) bool {
	if selected == 0 {
		return d == 7
	}
	return selected == d
}
