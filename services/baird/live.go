package main

import (
	"regexp"
	"strings"
	"time"
	"unicode"
)

// nameKey: "M+ LaLiga 1080p", "M. LaLiga" and "M+ LA LIGA FHD --> NEW ERA" all give "mlaliga", while
// every other word and number stays, so "DAZN LaLiga 2" keeps a key of its own.
func nameKey(name string) (key, resolution string) {
	head, tail := name, ""
	if i := strings.Index(name, "|"); i >= 0 {
		head, tail = name[:i], name[i:]
	}
	if i := strings.Index(head, "-->"); i >= 0 {
		head, tail = head[:i], head[i:]+tail
	}
	tailWords := toSet(words(tail))
	var kept []string
	for _, w := range words(head) {
		switch r, isTag := resolutionOf(w); {
		case isTag:
			if resolution == "" {
				resolution = r
			}
		default:
			kept = append(kept, w)
		}
	}
	if n := len(kept); n > 1 && tailWords[kept[n-1]] { // "X Shickat | shickat.online": the publisher's tag
		kept = kept[:n-1]
	}
	return strings.Join(kept, ""), resolution
}

var foldAccents = strings.NewReplacer(
	"á", "a", "à", "a", "ä", "a", "â", "a", "ã", "a", "é", "e", "è", "e", "ë", "e", "ê", "e",
	"í", "i", "ì", "i", "ï", "i", "î", "i", "ó", "o", "ò", "o", "ö", "o", "ô", "o", "õ", "o",
	"ú", "u", "ù", "u", "ü", "u", "û", "u", "ñ", "n", "ç", "c")

func words(s string) []string {
	return strings.FieldsFunc(foldAccents.Replace(strings.ToLower(s)), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

var heightTag = regexp.MustCompile(`^\d{3,4}p$`)

// resolutionOf reads a quality tag as bifrost's resolution suffix; plain HD and SD say none.
func resolutionOf(w string) (string, bool) {
	switch {
	case heightTag.MatchString(w):
		return w, true
	case w == "fhd":
		return "1080p", true
	case w == "uhd" || w == "4k":
		return "4K", true
	case w == "hd" || w == "sd":
		return "", true
	}
	return "", false
}

// liveness judges nothing unless the last catalogue read worked and all its live broadcasts have ids.
type liveness struct {
	live map[string]bool // content ids of the catalogue's live broadcasts; nil judges nothing
	at   time.Time       // when the catalogue was read
}

// dead: left out of a catalogue read after the source came in; a newer source is not judged yet.
func (l liveness) dead(id string, firstSeen time.Time) bool {
	return l.live != nil && firstSeen.Before(l.at) && !l.live[id]
}

// judge renews the verdict once every live broadcast of a catalogue read is translated or failed to;
// until then the last one holds, so dropped sources do not come back while new ones are translated.
func (s *store) judge() {
	if s.catalogErr != "" || s.catalogAt.IsZero() {
		s.judged = liveness{}
		return
	}
	l := liveness{live: map[string]bool{}, at: s.catalogAt}
	for _, e := range s.catalogue {
		for _, it := range e.Items {
			if it.Availability <= 0 {
				continue
			}
			id := s.ids[it.Infohash]
			if _, failed := s.failed[it.Infohash]; id == "" && !failed {
				return
			}
			l.live[id] = true
		}
	}
	delete(l.live, "")
	if len(l.live) == 0 {
		l.live = nil
	}
	s.judged = l
}

// target is a channel the list carries, which live catalogue broadcasts of the same name join.
type target struct{ name, key, resolution string }

// liveExtras gives each matching live broadcast to the target of its resolution, else the first one.
func (s *store) liveExtras(targets []target, taken map[string]bool) map[string][]string {
	byKey := map[string][]target{}
	for _, t := range targets {
		if t.key != "" {
			byKey[t.key] = append(byKey[t.key], t)
		}
	}
	out := map[string][]string{}
	for _, e := range s.catalogue {
		key, res := nameKey(e.Name)
		candidates := byKey[key]
		if len(candidates) == 0 {
			continue
		}
		to := candidates[0]
		for _, t := range candidates {
			if res != "" && t.resolution == res {
				to = t
				break
			}
		}
		for _, it := range e.Items {
			if id := s.ids[it.Infohash]; id != "" && it.Availability > 0 && !taken[id] {
				taken[id] = true
				out[to.name] = append(out[to.name], id)
			}
		}
	}
	return out
}
