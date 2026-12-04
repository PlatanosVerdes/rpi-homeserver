package main

import (
	"strings"
	"testing"
)

func TestNameKeyMatchesSpellingsOfOneChannel(t *testing.T) {
	t.Parallel()
	shickat := " | shickat.online (VPN) | shickat.blog | https://ipfs.io/ipns/k51qzi5uqu5dgni30z98"
	tests := []struct {
		channel, catalogue string
		match              bool
	}{
		{"DAZN LaLiga 1080p", "DAZN LaLiga", true},
		{"M+ LaLiga 1080p", "M. LaLiga", true},
		{"M+ Liga de Campeones 1080p", "M+ LIGA DE CAMPEONES FHD --> NEW ERA", true},
		{"DAZN 1 720p", "DAZN1", true},
		{"DAZN F1 720p", "DAZN F1 HD", true},
		{"DAZN F1 720p", "DAZN F1 Shickat" + shickat, true},
		{"M+ Deportes 3 1080p", "M. Deportes 3 HD", true},
		{"Real Madrid TV 1080p", "RealMadrid TV", true},
		{"Telefútbol", "TELEFUTBOL 4K", true},
		{"Red Bull TV", "Red Bull TV (1080p)", true},
		{"Eurosport", "Eurosport | eurosport.com", true},

		{"DAZN LaLiga 1080p", "DAZN LaLiga 2", false},
		{"DAZN LaLiga 1080p", "DAZN F1", false},
		{"DAZN LaLiga 1080p", "DAZN LA LIGA 1 FHD --> NEW ERA", false},
		{"M+ LaLiga 1080p", "M+ LaLiga Hypermotion", false},
		{"M+ LaLiga 1080p", "M. LaLiga TV Hypermotion 2", false},
		{"M+ LaLiga 1080p", "Movistar LaLiga Shickat" + shickat, false},
		{"M+ Liga de Campeones 1080p", "M. Liga de Campeones 11", false},
		{"M+ Liga de Campeones 1080p", "M+ LIGA DE CAMPEONES FHD (SAT) --> NEW ERA", false},
		{"DAZN 1 720p", "DAZN 1 Bar HD [DE]", false},
		{"Teledeporte 1080p", "TELEDEPORTE Spain", false},
		{"Sky Sports F1", "Sky Sport F1 [DE]", false},
		{"Red Bull TV", "Red Bull TV,Red Bull TV HD,Red Bull TV SD", false},
		{"1", "Eurosport 1 | eurosport.com", false},
	}
	for _, tt := range tests {
		t.Run(tt.channel+" ~ "+tt.catalogue, func(t *testing.T) {
			t.Parallel()
			a, _ := nameKey(tt.channel)
			b, _ := nameKey(tt.catalogue)
			if (a == b) != tt.match {
				t.Fatalf("keys %q and %q, want match %v", a, b, tt.match)
			}
		})
	}
}

func TestNameKeyReadsTheResolution(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		"DAZN F1 720p": "720p", "M+ DEPORTES FHD --> NEW ERA": "1080p", "Red Bull TV UHD": "4K",
		"Red Bull TV (1080p)": "1080p", "DAZN F1 HD": "", "DAZN4": "",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, got := nameKey(name); got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		})
	}
}

func TestListSourcesMissingFromTheCatalogueAreKept(t *testing.T) {
	t.Parallel()
	const (
		line720  = `#EXTINF:-1 tvg-id="NZ" group-title="NZAD",NZAD agiLaL 720p *`
		line1080 = `#EXTINF:-1 tvg-id="NZ" group-title="NZAD",NZAD agiLaL 1080p **`
	)
	s := openStore(t.TempDir())
	s.listed = []listed{
		{Name: "NZAD agiLaL 720p", Group: "NZAD", Sources: []upstream{{ID: "up-listed", Extinf: line720}, {ID: "up-private", Extinf: line720}}},
		{Name: "NZAD agiLaL 1080p", Group: "NZAD", Sources: []upstream{{ID: "up-private-2", Extinf: line1080}}},
	}
	s.choices.Pages = []page{{URL: "https://x", Name: "Qorvi Motor", Group: "MOTOR", IDs: []string{"pg-listed", "pg-private"}}}
	s.setCatalogue([]entry{
		{Name: "NZAD agiLaL", Items: []item{{Infohash: "h-plain", Availability: 1}}},
		{Name: "NZAD AGILAL FHD --> NEW ERA", Items: []item{{Infohash: "h-fhd", Availability: 0.8}}},
		{Name: "NZAD agiLaL Extra", Items: []item{{Infohash: "h-other", Availability: 1}}},
		{Name: "Elsewhere", Items: []item{{Infohash: "h-up", Availability: 1}, {Infohash: "h-pg", Availability: 1}}},
	}, nil)
	s.learnIDs(map[string]string{"h-plain": "cat-plain", "h-fhd": "cat-fhd", "h-other": "cat-other", "h-up": "up-listed", "h-pg": "pg-listed"})
	if err := s.render(); err != nil {
		t.Fatal(err)
	}
	if got, want := idsIn(s.m3u), "up-listed,up-private,cat-plain,up-private-2,cat-fhd,pg-listed,pg-private"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestAddedSourcesJoinTheirChannel(t *testing.T) {
	t.Parallel()
	s := openStore(t.TempDir())
	s.listed = []listed{
		{Name: "M+ LaLiga 720p", Sources: []upstream{{ID: "a", Extinf: `#EXTINF:-1 tvg-id="LL" group-title="LA LIGA",M+ LaLiga 720p *`}}},
		{Name: "M+ LaLiga 1080p", Sources: []upstream{{ID: "b", Extinf: `#EXTINF:-1 tvg-id="LL" group-title="LA LIGA",M+ LaLiga 1080p **`}}},
	}
	s.choices.Pages = []page{{URL: "https://x", Name: "Sky Sports F1", Group: "FORMULA 1", IDs: []string{"p"}}}
	s.catalogue = []entry{
		{Name: "M. LaLiga", Items: []item{{Infohash: "h1", Availability: 1}, {Infohash: "h-gone", Availability: 0}}},
		{Name: "M+ LALIGA FHD --> NEW ERA", Items: []item{{Infohash: "h2", Availability: 1}, {Infohash: "h-dup", Availability: 1}}},
		{Name: "SKY SPORTS F1 HD", Items: []item{{Infohash: "h3", Availability: 1}}},
	}
	s.ids = map[string]string{"h1": "c1", "h2": "c2", "h-dup": "b", "h3": "c3", "h-gone": "c-gone"}
	if err := s.render(); err != nil {
		t.Fatal(err)
	}
	want := "#EXTM3U\n" +
		"#EXTINF:-1 tvg-id=\"LL\" group-title=\"LA LIGA\",M+ LaLiga 720p *\nacestream://a\n" +
		"#EXTINF:-1 tvg-id=\"LL\" group-title=\"LA LIGA\",M+ LaLiga 720p\nacestream://c1\n" +
		"#EXTINF:-1 tvg-id=\"LL\" group-title=\"LA LIGA\",M+ LaLiga 1080p **\nacestream://b\n" +
		"#EXTINF:-1 tvg-id=\"LL\" group-title=\"LA LIGA\",M+ LaLiga 1080p\nacestream://c2\n" +
		"#EXTINF:-1 group-title=\"FORMULA 1\",Sky Sports F1\nacestream://p\n" +
		"#EXTINF:-1 group-title=\"FORMULA 1\",Sky Sports F1\nacestream://c3\n"
	if s.m3u != want {
		t.Fatalf("got\n%s\nwant\n%s", s.m3u, want)
	}
	if s.added["M+ LaLiga 720p"] != 1 || s.added["M+ LaLiga 1080p"] != 1 || s.added["Sky Sports F1"] != 1 {
		t.Fatalf("added %v", s.added)
	}
}

func TestMissingIDsAreThePickedThenTheChannelsOfTheList(t *testing.T) {
	t.Parallel()
	s := openStore(t.TempDir())
	s.listed = []listed{{Name: "Qorvi Motor 1080p", Sources: []upstream{{ID: "x", Extinf: "#EXTINF:-1,Qorvi Motor 1080p"}}}}
	s.catalogue = []entry{
		{Name: "Other", Items: []item{{Infohash: "rest", Availability: 1}}},
		{Name: "Qorvi Motor HD", Items: []item{{Infohash: "named", Availability: 1}, {Infohash: "named-off"}, {Infohash: "named-failed", Availability: 1}}},
		{Name: "Mine", Items: []item{{Infohash: "picked"}, {Infohash: "picked-failed"}}},
	}
	s.choices.Picked = []string{"Mine"}
	s.translateFailed("named-failed")
	s.translateFailed("picked-failed")
	if got := strings.Join(s.missingIDs(), ","); got != "picked,named" {
		t.Fatalf("got %s", got)
	}
}

func idsIn(m3u string) string {
	var ids []string
	for _, l := range strings.Split(m3u, "\n") {
		if id, ok := strings.CutPrefix(l, "acestream://"); ok {
			ids = append(ids, id)
		}
	}
	return strings.Join(ids, ",")
}

func TestAPageWithoutIDsTakesNoBroadcasts(t *testing.T) {
	t.Parallel()
	s := openStore(t.TempDir())
	s.choices.Pages = []page{{URL: "https://x", Name: "Sky Sports F1", Error: "no acestream links"}}
	s.catalogue = []entry{{Name: "SKY SPORTS F1 HD", Items: []item{{Infohash: "h1", Availability: 1}}}}
	s.ids = map[string]string{"h1": "c1"}
	s.render()
	if s.channels != 0 || idsIn(s.m3u) != "" {
		t.Fatalf("got %d channels: %s", s.channels, s.m3u)
	}
}
