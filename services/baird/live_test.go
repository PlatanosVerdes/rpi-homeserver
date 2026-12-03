package main

import (
	"errors"
	"strings"
	"testing"
	"time"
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

func TestRenderDropsDeadSourcesAndAddsLiveOnes(t *testing.T) {
	t.Parallel()
	read := time.Now()
	before, after := read.Add(-time.Hour), read.Add(time.Minute)
	const (
		line720  = `#EXTINF:-1 tvg-id="LL" group-title="LA LIGA",M+ LaLiga 720p *`
		line1080 = `#EXTINF:-1 tvg-id="LL" group-title="LA LIGA",M+ LaLiga 1080p **`
	)
	listed := []listed{
		{Name: "M+ LaLiga 720p", Group: "LA LIGA", Sources: []upstream{{ID: "up-live", Extinf: line720}, {ID: "up-dead", Extinf: line720}}},
		{Name: "M+ LaLiga 1080p", Group: "LA LIGA", Sources: []upstream{{ID: "up-dead-2", Extinf: line1080}}},
	}
	pages := []page{{URL: "https://x", Name: "Sky Sports F1", Group: "FORMULA 1", IDs: []string{"pg-live", "pg-dead"}}}
	catalogue := []entry{
		{Name: "M. LaLiga", Items: []item{{Infohash: "h-plain", Availability: 1}}},
		{Name: "M+ LALIGA FHD --> NEW ERA", Items: []item{{Infohash: "h-fhd", Availability: 0.8}}},
		{Name: "M. LaLiga TV Hypermotion", Items: []item{{Infohash: "h-other", Availability: 1}}},
		{Name: "Sky Sports F1", Items: []item{{Infohash: "h-page", Availability: 1}}},
		{Name: "Elsewhere", Items: []item{{Infohash: "h-up", Availability: 1}, {Infohash: "h-pg", Availability: 1}}},
	}
	allIDs := map[string]string{"h-plain": "cat-plain", "h-fhd": "cat-fhd", "h-other": "cat-other", "h-page": "pg-live", "h-up": "up-live", "h-pg": "pg-live"}

	everything := "up-live,up-dead,up-dead-2,pg-live,pg-dead"
	withExtras := "up-live,up-dead,cat-plain,up-dead-2,cat-fhd,pg-live,pg-dead"
	tests := []struct {
		name       string
		catalogErr string
		catalogAt  time.Time
		ids        map[string]string
		firstSeen  time.Time
		want       string
		dead       int
	}{
		{name: "dead dropped, live added by resolution", catalogAt: read, ids: allIDs, firstSeen: before,
			want: "up-live,cat-plain,cat-fhd,pg-live", dead: 3},
		{name: "catalogue failed, nothing dropped", catalogErr: "HTTP 502", catalogAt: read, ids: allIDs, firstSeen: before,
			want: withExtras},
		{name: "catalogue never read, nothing dropped", ids: allIDs, firstSeen: before, want: withExtras},
		{name: "a live broadcast not translated yet, nothing dropped", catalogAt: read, firstSeen: before,
			ids: map[string]string{"h-up": "up-live"}, want: everything},
		{name: "sources newer than the catalogue are kept", catalogAt: read, ids: allIDs, firstSeen: after,
			want: withExtras},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := openStore(t.TempDir())
			s.listed, s.choices.Pages, s.catalogue = listed, pages, catalogue
			s.catalogErr, s.catalogAt, s.ids = tt.catalogErr, tt.catalogAt, tt.ids
			s.judge()
			s.firstSeen = map[string]time.Time{}
			for _, id := range strings.Split(everything, ",") {
				s.firstSeen[id] = tt.firstSeen
			}
			if err := s.render(); err != nil {
				t.Fatal(err)
			}
			if got := idsIn(s.m3u); got != tt.want {
				t.Fatalf("got %s, want %s", got, tt.want)
			}
			dead := 0
			for _, n := range s.dead {
				dead += n
			}
			if dead != tt.dead {
				t.Fatalf("dead %d, want %d", dead, tt.dead)
			}
		})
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

func TestALastCompleteVerdictHoldsWhileNewBroadcastsAreTranslated(t *testing.T) {
	t.Parallel()
	s := openStore(t.TempDir())
	s.listed = []listed{{Name: "C", Sources: []upstream{{ID: "live", Extinf: "#EXTINF:-1,C"}, {ID: "dead", Extinf: "#EXTINF:-1,C"}}}}
	long := time.Now().Add(-time.Hour)
	s.firstSeen = map[string]time.Time{"live": long, "dead": long}
	first := []entry{{Name: "X", Items: []item{{Infohash: "h1", Availability: 1}}}}
	s.setCatalogue(first, nil)
	s.render()
	if got := idsIn(s.m3u); got != "live,dead" {
		t.Fatalf("got %s, judged before the catalogue was translated", got)
	}
	s.learnIDs(map[string]string{"h1": "live"})
	s.render()
	s.setCatalogue(append(first, entry{Name: "New", Items: []item{{Infohash: "h-new", Availability: 1}}}), nil)
	s.render()
	if got := idsIn(s.m3u); got != "live" {
		t.Fatalf("got %s, the dead source came back before the new catalogue was translated", got)
	}
	s.setCatalogue(nil, errors.New("engine down"))
	s.render()
	if got := idsIn(s.m3u); got != "live,dead" {
		t.Fatalf("got %s, a failed read must judge nothing", got)
	}
}

func TestMissingIDsPutChannelsOfTheListFirst(t *testing.T) {
	t.Parallel()
	s := openStore(t.TempDir())
	s.listed = []listed{{Name: "DAZN F1 1080p", Sources: []upstream{{ID: "x", Extinf: "#EXTINF:-1,DAZN F1 1080p"}}}}
	s.catalogue = []entry{
		{Name: "Other", Items: []item{{Infohash: "rest", Availability: 1}, {Infohash: "dead"}}},
		{Name: "DAZN F1 HD", Items: []item{{Infohash: "named", Availability: 1}}},
		{Name: "Mine", Items: []item{{Infohash: "picked"}}},
	}
	s.choices.Picked = []string{"Mine"}
	if got := strings.Join(s.missingIDs(), ","); got != "picked,named,rest" {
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

func TestTheFirstRenderAfterAStartIsJudged(t *testing.T) {
	t.Parallel()
	s := openStore(t.TempDir())
	s.listed = []listed{{Name: "C", Sources: []upstream{{ID: "live", Extinf: "#EXTINF:-1,C"}, {ID: "dead", Extinf: "#EXTINF:-1,C"}}}}
	s.ids = map[string]string{"h1": "live"}
	s.setCatalogue([]entry{{Name: "X", Items: []item{{Infohash: "h1", Availability: 1}}}}, nil)
	s.render()
	if got := idsIn(s.m3u); got != "live" {
		t.Fatalf("got %s, the start's catalogue read must judge what the list had", got)
	}
}

func TestAnUntranslatableBroadcastDoesNotHoldTheVerdict(t *testing.T) {
	t.Parallel()
	s := openStore(t.TempDir())
	s.listed = []listed{{Name: "C", Sources: []upstream{{ID: "live", Extinf: "#EXTINF:-1,C"}, {ID: "dead", Extinf: "#EXTINF:-1,C"}}}}
	s.ids = map[string]string{"h1": "live"}
	s.setCatalogue([]entry{{Name: "X", Items: []item{{Infohash: "h1", Availability: 1}, {Infohash: "broken", Availability: 1}}}}, nil)
	s.firstSeen = map[string]time.Time{"live": s.openedAt, "dead": s.openedAt}
	s.render()
	if got := idsIn(s.m3u); got != "live,dead" {
		t.Fatalf("got %s, judged before every broadcast was tried", got)
	}
	s.translateFailed("broken")
	s.render()
	if got := idsIn(s.m3u); got != "live" {
		t.Fatalf("got %s", got)
	}
	if got := s.missingIDs(); len(got) != 0 {
		t.Fatalf("a failed infohash is asked again at once: %v", got)
	}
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
