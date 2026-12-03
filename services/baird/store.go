package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// page is a web page that links acestream ids; every id on it is one more source of one channel.
type page struct {
	URL     string    `json:"url"`
	Name    string    `json:"name"`
	Group   string    `json:"group,omitempty"`
	IDs     []string  `json:"ids,omitempty"`
	Checked time.Time `json:"checked,omitempty"`
	Error   string    `json:"error,omitempty"`
}

// choices is everything decided in the UI, the one file worth backing up.
type choices struct {
	Pages      []page   `json:"pages"`
	Picked     []string `json:"picked"`
	Categories []string `json:"categories,omitempty"`
	Countries  []string `json:"countries,omitempty"` // narrows the categories; none means any country
	Excluded   []string `json:"excluded,omitempty"`  // unticked although the rule takes it

	// The lists bifrost reads: everything shows unless hidden here.
	HiddenGroups []string `json:"hiddenGroups,omitempty"`
	Hidden       []string `json:"hidden,omitempty"`
	Shown        []string `json:"shown,omitempty"` // shown although its group is hidden
	KnownGroups  []string `json:"knownGroups,omitempty"`
	NewGroups    []string `json:"newGroups,omitempty"` // appeared upstream after the first read, hidden until switched on
}

type store struct {
	dir string

	mu         sync.Mutex
	choices    choices
	catalogue  []entry
	catalogAt  time.Time
	catalogErr string
	listed     []listed  // the upstream lists, with what they dropped lately
	header     string    // their #EXTM3U line, which names the guide
	upstreamAt time.Time // the last read; a source seen before it is kept, not listed
	listsErr   string
	ids        map[string]string    // infohash -> content id; they never change
	failed     map[string]time.Time // infohashes the engine could not translate, and when
	openedAt   time.Time
	firstSeen  map[string]time.Time // when each id of the lists and pages came into the list; nil before the first render
	judged     liveness             // the last catalogue whose live broadcasts all had ids
	m3u        string
	builtAt    time.Time
	channels   int
	sources    int
	dead       map[string]int // per channel, sources left out as not live
	added      map[string]int // per channel, live catalogue broadcasts added to it
}

func openStore(dir string) *store {
	s := &store{dir: dir, ids: map[string]string{}, failed: map[string]time.Time{}, openedAt: time.Now()}
	readJSON(s.path("choices.json"), &s.choices)
	readJSON(s.path("catalogue.json"), &s.catalogue)
	readJSON(s.path("ids.json"), &s.ids)
	var up struct {
		Header   string   `json:"header"`
		Channels []listed `json:"channels"`
	}
	readJSON(s.path("upstream.json"), &up)
	s.header, s.listed = up.Header, up.Channels
	return s
}

func (s *store) path(name string) string { return filepath.Join(s.dir, name) }

// setPicked ticks or unticks channels; unticking one a picked category covers excludes it.
func (s *store) setPicked(names []string, picked bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	byName := map[string]entry{}
	for _, e := range s.catalogue {
		byName[e.Name] = e
	}
	pickedSet, excluded := toSet(s.choices.Picked), toSet(s.choices.Excluded)
	for _, n := range names {
		pickedSet[n] = picked
		excluded[n] = !picked && s.ruled(byName[n])
	}
	s.choices.Picked, s.choices.Excluded = fromSet(pickedSet), fromSet(excluded)
	s.saveChoices()
}

func (s *store) setCategories(names []string, picked bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.choices.Categories = toggle(s.choices.Categories, names, picked)
	s.saveChoices()
}

func (s *store) setCountries(names []string, picked bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.choices.Countries = toggle(s.choices.Countries, names, picked)
	s.saveChoices()
}

func toggle(values, names []string, on bool) []string {
	set := toSet(values)
	for _, n := range names {
		set[n] = on
	}
	return fromSet(set)
}

func (s *store) addPage(p page) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.choices.Pages {
		if existing.URL == p.URL {
			return fmt.Errorf("already listed")
		}
	}
	s.choices.Pages = append(s.choices.Pages, p)
	s.saveChoices()
	return nil
}

func (s *store) removePage(url string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.choices.Pages[:0]
	for _, p := range s.choices.Pages {
		if p.URL != url {
			kept = append(kept, p)
		}
	}
	s.choices.Pages = kept
	s.saveChoices()
}

// pageResult keeps a page's last ids when a fetch fails, so a site down for an hour drops nothing.
func (s *store) pageResult(url string, ids []string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.choices.Pages {
		p := &s.choices.Pages[i]
		if p.URL != url {
			continue
		}
		p.Checked = time.Now()
		if err != nil {
			p.Error = err.Error()
		} else {
			p.IDs, p.Error = ids, ""
		}
	}
	s.saveChoices()
}

func (s *store) setCatalogue(c []entry, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.judge()
	if err != nil {
		s.catalogErr = err.Error()
		return
	}
	s.catalogue, s.catalogAt, s.catalogErr = c, time.Now(), ""
	writeJSON(s.path("catalogue.json"), c)
}

// missingIDs lists the infohashes the engine still has to translate: the picked ones, then live ones
// named like a channel of the list, then the rest of the live ones, which only tell what is live.
func (s *store) missingIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	channelKeys := map[string]bool{}
	for _, t := range s.targets() {
		channelKeys[t.key] = true
	}
	var picked, named, rest []string
	queued := map[string]bool{}
	for _, e := range s.pickedEntries() {
		for _, it := range e.Items {
			if s.ids[it.Infohash] == "" && !queued[it.Infohash] {
				queued[it.Infohash] = true
				picked = append(picked, it.Infohash)
			}
		}
	}
	for _, e := range s.catalogue {
		key, _ := nameKey(e.Name)
		for _, it := range e.Items {
			if it.Availability <= 0 || s.ids[it.Infohash] != "" || queued[it.Infohash] || time.Since(s.failed[it.Infohash]) < retryFailed {
				continue
			}
			queued[it.Infohash] = true
			if channelKeys[key] {
				named = append(named, it.Infohash)
			} else {
				rest = append(rest, it.Infohash)
			}
		}
	}
	return slices.Concat(picked, named, rest)
}

func (s *store) learnIDs(found map[string]string) {
	if len(found) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range found {
		s.ids[k] = v
		delete(s.failed, k)
	}
	s.judge()
}

func (s *store) translateFailed(infohash string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failed[infohash] = time.Now()
	s.judge()
}

func (s *store) saveIDs() {
	s.mu.Lock()
	defer s.mu.Unlock()
	writeJSON(s.path("ids.json"), s.ids)
}

func (s *store) pickedEntries() []entry {
	var out []entry
	for _, e := range s.catalogue {
		if s.included(e) {
			out = append(out, e)
		}
	}
	return out
}

func (s *store) included(e entry) bool {
	if slices.Contains(s.choices.Picked, e.Name) {
		return true
	}
	return s.ruled(e) && !slices.Contains(s.choices.Excluded, e.Name)
}

// allCategories picked takes every category, so "everything from Spain" is one rule.
const allCategories = "*"

// ruled: a live channel of one of the picked categories, and of one of the picked countries when any
// is. Dead ones stay out until the engine sees them live again, so a category does not flood the list.
func (s *store) ruled(e entry) bool {
	anyCategory := slices.Contains(s.choices.Categories, allCategories)
	if !(anyCategory || overlaps(s.choices.Categories, e.Categories)) || !slices.ContainsFunc(e.Items, func(it item) bool { return it.Availability > 0 }) {
		return false
	}
	return len(s.choices.Countries) == 0 || overlaps(s.choices.Countries, countriesOf(e))
}

// countriesOf names a channel with no country "-", so it can be picked like one.
func countriesOf(e entry) []string {
	if len(e.Countries) == 0 {
		return []string{"-"}
	}
	return e.Countries
}

func overlaps(a, b []string) bool {
	for _, v := range b {
		if slices.Contains(a, v) {
			return true
		}
	}
	return false
}

func toSet(values []string) map[string]bool {
	set := make(map[string]bool, len(values))
	for _, v := range values {
		set[v] = true
	}
	return set
}

func fromSet(set map[string]bool) []string {
	var out []string
	for v, on := range set {
		if on {
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}

// targets are the channels of the lists and pages that live catalogue broadcasts may join.
func (s *store) targets() []target {
	var out []target
	add := func(name string) {
		key, res := nameKey(name)
		out = append(out, target{name: name, key: key, resolution: res})
	}
	for _, c := range s.listed {
		if s.shown(c) && len(c.Sources) > 0 {
			add(c.Name)
		}
	}
	for _, p := range s.choices.Pages {
		if len(p.IDs) > 0 {
			add(p.Name)
		}
	}
	return out
}

// render writes baird.m3u: the shown channels of the upstream lists as they wrote them, then the
// pages, then the picked catalogue channels by name. Sources the catalogue shows dead are left out,
// and live catalogue broadcasts named like a channel join it.
func (s *store) render() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	seen := map[string]time.Time{}
	dead := map[string]int{}
	alive := func(channel, id string) bool {
		first, ok := s.firstSeen[id]
		switch {
		case ok:
		case s.firstSeen == nil: // the first render follows the start's catalogue read, which judges it
			first = s.openedAt
		default:
			first = now
		}
		seen[id] = first
		if s.judged.dead(id, first) {
			dead[channel]++
			return false
		}
		return true
	}

	type source struct{ extinf, id string }
	type channel struct {
		name, line string // line: the extinf a broadcast added from the catalogue gets
		sources    []source
	}
	var chans []channel
	taken := map[string]bool{}
	for _, c := range s.listed {
		if !s.shown(c) || len(c.Sources) == 0 {
			continue
		}
		ch := channel{name: c.Name, line: sourceMarker.ReplaceAllString(c.Sources[0].Extinf, "")}
		for _, src := range c.Sources {
			if alive(c.Name, src.ID) {
				ch.sources = append(ch.sources, source{src.Extinf, src.ID})
				taken[src.ID] = true
			}
		}
		chans = append(chans, ch)
	}
	for _, p := range s.choices.Pages {
		ch := channel{name: p.Name, line: extinf(p.Name, p.Group, "")}
		for _, id := range p.IDs {
			if alive(p.Name, id) {
				ch.sources = append(ch.sources, source{ch.line, id})
				taken[id] = true
			}
		}
		chans = append(chans, ch)
	}
	entries := s.pickedEntries()
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	for _, e := range entries {
		ch := channel{name: e.Name, line: extinf(e.Name, groupOf(e), e.Icon)}
		for _, it := range e.Items {
			if id := s.ids[it.Infohash]; id != "" {
				ch.sources = append(ch.sources, source{ch.line, id})
				taken[id] = true
			}
		}
		chans = append(chans, ch)
	}

	extras := s.liveExtras(s.targets(), taken)
	added := map[string]int{}
	var b strings.Builder
	if s.header != "" {
		b.WriteString(s.header + "\n")
	} else {
		b.WriteString("#EXTM3U\n")
	}
	channels, sources := 0, 0
	for _, ch := range chans {
		for _, id := range extras[ch.name] {
			ch.sources = append(ch.sources, source{ch.line, id})
		}
		added[ch.name] += len(extras[ch.name])
		delete(extras, ch.name)
		if len(ch.sources) > 0 {
			channels++
		}
		for _, src := range ch.sources {
			fmt.Fprintf(&b, "%s\nacestream://%s\n", src.extinf, src.id)
			sources++
		}
	}
	s.firstSeen, s.dead, s.added = seen, dead, added
	s.m3u, s.builtAt, s.channels, s.sources = b.String(), now, channels, sources
	return writeFile(s.path("baird.m3u"), []byte(s.m3u))
}

func extinf(name, group, logo string) string {
	line := "#EXTINF:-1"
	if logo != "" {
		line += ` tvg-logo="` + clean(logo) + `"`
	}
	return line + ` group-title="` + clean(group) + `",` + clean(name)
}

func (s *store) knownIcon(u string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.catalogue {
		if u != "" && e.Icon == u {
			return true
		}
	}
	for _, c := range s.listed {
		if u != "" && c.Logo == u {
			return true
		}
	}
	return false
}

func (s *store) playlist() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m3u
}

func (s *store) saveChoices() {
	writeJSON(s.path("choices.json"), s.choices)
}

func groupOf(e entry) string {
	if len(e.Categories) == 0 {
		return "OTROS"
	}
	return strings.ToUpper(e.Categories[0])
}

// clean keeps a value inside its quotes; a comma would also cut the name, read after the last one.
func clean(v string) string {
	return strings.NewReplacer(`"`, "'", ",", " ", "\n", " ", "\r", " ").Replace(strings.TrimSpace(v))
}

func readJSON(path string, v any) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	if err := json.Unmarshal(b, v); err != nil {
		log.Printf("baird: %s: %v", path, err)
	}
}

func writeJSON(path string, v any) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err == nil {
		err = writeFile(path, b)
	}
	if err != nil {
		log.Printf("baird: %s: %v", path, err)
	}
}

func writeFile(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
