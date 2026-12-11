package sys

import "testing"

func TestServeLogLikeKeyword(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{in: "abc", want: "%abc%"},
		{in: "100%_done\\now", want: `%100!%!_done\now%`},
		{in: `%`, want: `%!%%`},
		{in: `a!b`, want: `%a!!b%`},
	}
	for _, c := range cases {
		if got := serveLogLikeKeyword(c.in); got != c.want {
			t.Errorf("serveLogLikeKeyword(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
