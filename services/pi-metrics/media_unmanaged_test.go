package main

import "testing"

func TestUnmanagedTorrent(t *testing.T) {
	cases := []struct {
		name, category, tags string
		want                 bool
	}{
		{"bare", "", "", true},
		{"only a tracker tag", "", "private, torrentleech", true},
		{"in a category", "radarr", "", false},
		{"ratio grab", "", "ratio", false},
		{"taken out of its category after noHL", "", "noHL, private, torrentleech", false},
		{"cross-seed", "", "cross-seed", false},
		{"a tag that only contains one", "", "ratio-old", true},
	}
	for _, c := range cases {
		if got := unmanagedTorrent(c.category, c.tags); got != c.want {
			t.Errorf("%s: got %t, want %t", c.name, got, c.want)
		}
	}
}
