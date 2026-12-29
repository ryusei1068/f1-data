package timing

import (
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"
)

// Event is the normalized envelope shared by the cache, replay, and gateway.
type Event struct {
	SessionTimeMS int64        `json:"session_time_ms"`
	Kind          string       `json:"kind"`
	Position      *Position    `json:"position,omitempty"`
	Interval      *Interval    `json:"interval,omitempty"`
	Lap           *Lap         `json:"lap,omitempty"`
	Pit           *Pit         `json:"pit,omitempty"`
	RaceControl   *RaceControl `json:"race_control,omitempty"`
	Tyre          *TyreChange  `json:"tyre,omitempty"`
	Weather       *Weather     `json:"weather,omitempty"`
}

type Position struct {
	DriverNumber int `json:"driver_number"`
	Position     int `json:"position"`
}
type Interval struct {
	DriverNumber int `json:"driver_number"`
	GapToLeader  any `json:"gap_to_leader"`
	Interval     any `json:"interval"`
}
type Lap struct {
	DriverNumber    int     `json:"driver_number"`
	LapNumber       int     `json:"lap_number"`
	LapDuration     float64 `json:"lap_duration"`
	DurationSector1 float64 `json:"duration_sector_1"`
	DurationSector2 float64 `json:"duration_sector_2"`
	DurationSector3 float64 `json:"duration_sector_3"`
}
type Pit struct {
	DriverNumber int     `json:"driver_number"`
	LapNumber    int     `json:"lap_number"`
	PitDuration  float64 `json:"pit_duration"`
}
type RaceControl struct {
	Category string `json:"category"`
	Flag     string `json:"flag"`
	Message  string `json:"message"`
}
type TyreChange struct {
	DriverNumber   int    `json:"driver_number"`
	StintNumber    int    `json:"stint_number"`
	LapStart       int    `json:"lap_start"`
	LapEnd         int    `json:"lap_end"`
	Compound       string `json:"compound"`
	TyreAgeAtStart int    `json:"tyre_age_at_start"`
}
type Stint struct {
	DriverNumber   int    `json:"driver_number"`
	StintNumber    int    `json:"stint_number"`
	LapStart       int    `json:"lap_start"`
	LapEnd         int    `json:"lap_end"`
	Compound       string `json:"compound"`
	TyreAgeAtStart int    `json:"tyre_age_at_start"`
}
type Weather struct {
	AirTemperature   float64 `json:"air_temperature"`
	TrackTemperature float64 `json:"track_temperature"`
	WindDirection    int     `json:"wind_direction"`
	WindSpeed        float64 `json:"wind_speed"`
	Rainfall         bool    `json:"rainfall"`
}

type Driver struct {
	Number  int    `json:"driver_number"`
	Acronym string `json:"name_acronym"`
	Team    string `json:"team_name"`
	Color   string `json:"team_colour"`
}
type Entry struct {
	Number          int             `json:"driver_number"`
	Acronym         string          `json:"acronym"`
	Team            string          `json:"team"`
	Color           string          `json:"color"`
	Position        int             `json:"position"`
	Gap             any             `json:"gap_to_leader,omitempty"`
	Interval        any             `json:"interval,omitempty"`
	LastLap         float64         `json:"last_lap,omitempty"`
	BestLap         float64         `json:"best_lap,omitempty"`
	Sector1         float64         `json:"sector_1,omitempty"`
	Sector2         float64         `json:"sector_2,omitempty"`
	Sector3         float64         `json:"sector_3,omitempty"`
	PitCount        int             `json:"pit_count"`
	Compound        string          `json:"compound,omitempty"`
	TyreAge         int             `json:"tyre_age,omitempty"`
	StintNumber     int             `json:"stint_number,omitempty"`
	StintStartLap   int             `json:"-"`
	TyreAgeAtStart  int             `json:"-"`
	PositionHistory []PositionPoint `json:"position_history,omitempty"`
}
type PositionPoint struct {
	Lap      int `json:"lap"`
	Position int `json:"position"`
}
type Snapshot struct {
	SessionKey    string       `json:"session_key"`
	SessionTimeMS int64        `json:"session_time_ms"`
	DurationMS    int64        `json:"duration_ms"`
	Drivers       []Entry      `json:"drivers"`
	Banner        *RaceControl `json:"banner,omitempty"`
	Weather       *Weather     `json:"weather,omitempty"`
	Events        int          `json:"events"`
	Year          int          `json:"year,omitempty"`
	SessionName   string       `json:"session_name,omitempty"`
	MeetingName   string       `json:"meeting_name,omitempty"`
	OfficialName  string       `json:"meeting_official_name,omitempty"`
	Location      string       `json:"location,omitempty"`
	CountryName   string       `json:"country_name,omitempty"`
	CircuitName   string       `json:"circuit_name,omitempty"`
}
type Cache struct {
	SessionKey   string    `json:"session_key"`
	FetchedAt    time.Time `json:"fetched_at"`
	SessionStart time.Time `json:"session_start"`
	Drivers      []Driver  `json:"drivers"`
	Events       []Event   `json:"events"`
	Results      []Result  `json:"session_result,omitempty"`
	Stints       []Stint   `json:"stints,omitempty"`
	Weather      []Weather `json:"weather,omitempty"`
	Year         int       `json:"year,omitempty"`
	SessionName  string    `json:"session_name,omitempty"`
	MeetingKey   string    `json:"meeting_key,omitempty"`
	MeetingName  string    `json:"meeting_name,omitempty"`
	OfficialName string    `json:"meeting_official_name,omitempty"`
	Location     string    `json:"location,omitempty"`
	CountryName  string    `json:"country_name,omitempty"`
	CircuitName  string    `json:"circuit_name,omitempty"`
}
type Result struct {
	DriverNumber int `json:"driver_number"`
	Position     int `json:"position"`
}

func VerifyResults(snapshot Snapshot, results []Result) error {
	positions := make(map[int]int, len(snapshot.Drivers))
	for _, driver := range snapshot.Drivers {
		positions[driver.Number] = driver.Position
	}
	for _, result := range results {
		if actual := positions[result.DriverNumber]; actual != result.Position {
			return fmt.Errorf("driver %d: replay position %d, session_result position %d", result.DriverNumber, actual, result.Position)
		}
	}
	return nil
}

type State struct {
	mu             sync.RWMutex
	snapshot       Snapshot
	byNumber       map[int]*Entry
	lastApplied    map[int]int64
	currentLap     map[int]int
	stintStartLap  map[int]int
	tyreAgeAtStart map[int]int
}

func NewState(session string, drivers []Driver) *State {
	s := &State{snapshot: Snapshot{SessionKey: session}, byNumber: map[int]*Entry{}, lastApplied: map[int]int64{}, currentLap: map[int]int{}, stintStartLap: map[int]int{}, tyreAgeAtStart: map[int]int{}}
	for _, d := range drivers {
		s.byNumber[d.Number] = &Entry{Number: d.Number, Acronym: d.Acronym, Team: d.Team, Color: d.Color}
	}
	return s
}
func Restore(snapshot Snapshot) *State {
	s := NewState(snapshot.SessionKey, nil)
	copied := cloneSnapshot(snapshot)
	drivers := copied.Drivers
	copied.Drivers = nil
	s.snapshot = copied
	for _, driver := range drivers {
		copy := driver
		s.byNumber[driver.Number] = &copy
		s.lastApplied[driver.Number] = snapshot.SessionTimeMS
		if n := len(driver.PositionHistory); n > 0 {
			s.currentLap[driver.Number] = driver.PositionHistory[n-1].Lap
		}
		s.stintStartLap[driver.Number] = driver.StintStartLap
		s.tyreAgeAtStart[driver.Number] = driver.TyreAgeAtStart
	}
	return s
}
func (s *State) Replace(snapshot Snapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	copied := cloneSnapshot(snapshot)
	drivers := copied.Drivers
	copied.Drivers = nil
	s.snapshot = copied
	s.byNumber = make(map[int]*Entry, len(snapshot.Drivers))
	s.lastApplied = make(map[int]int64, len(snapshot.Drivers))
	s.currentLap = make(map[int]int, len(snapshot.Drivers))
	s.stintStartLap = make(map[int]int, len(snapshot.Drivers))
	s.tyreAgeAtStart = make(map[int]int, len(snapshot.Drivers))
	for _, driver := range drivers {
		copy := driver
		s.byNumber[driver.Number] = &copy
		s.lastApplied[driver.Number] = snapshot.SessionTimeMS
		if n := len(driver.PositionHistory); n > 0 {
			s.currentLap[driver.Number] = driver.PositionHistory[n-1].Lap
		}
		s.stintStartLap[driver.Number] = driver.StintStartLap
		s.tyreAgeAtStart[driver.Number] = driver.TyreAgeAtStart
	}
}
func (s *State) Apply(e Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	driver := 0
	switch e.Kind {
	case "position":
		driver = e.Position.DriverNumber
	case "interval", "intervals":
		driver = e.Interval.DriverNumber
	case "lap", "laps":
		driver = e.Lap.DriverNumber
	case "pit":
		driver = e.Pit.DriverNumber
	case "tyre":
		driver = e.Tyre.DriverNumber
	}
	if driver != 0 && e.SessionTimeMS < s.lastApplied[driver] {
		return
	}
	if e.SessionTimeMS > s.snapshot.SessionTimeMS {
		s.snapshot.SessionTimeMS = e.SessionTimeMS
	}
	s.snapshot.Events++
	if driver != 0 {
		s.lastApplied[driver] = e.SessionTimeMS
	}
	entry := s.byNumber[driver]
	switch e.Kind {
	case "position":
		if entry != nil {
			entry.Position = e.Position.Position
			s.recordPosition(driver, entry.Position)
		}
	case "interval", "intervals":
		if entry != nil {
			entry.Gap = e.Interval.GapToLeader
			entry.Interval = e.Interval.Interval
		}
	case "lap", "laps":
		if entry != nil {
			entry.LastLap = e.Lap.LapDuration
			entry.Sector1 = e.Lap.DurationSector1
			entry.Sector2 = e.Lap.DurationSector2
			entry.Sector3 = e.Lap.DurationSector3
			s.currentLap[driver] = e.Lap.LapNumber
			s.recordPosition(driver, entry.Position)
			if entry.BestLap == 0 || (e.Lap.LapDuration > 0 && e.Lap.LapDuration < entry.BestLap) {
				entry.BestLap = e.Lap.LapDuration
			}
			if entry.StintNumber > 0 {
				entry.TyreAge = s.tyreAgeAtStart[driver] + e.Lap.LapNumber - s.stintStartLap[driver] + 1
				if entry.TyreAge < 0 {
					entry.TyreAge = 0
				}
			}
		}
	case "pit":
		if entry != nil {
			entry.PitCount++
		}
	case "race_control":
		s.snapshot.Banner = e.RaceControl
	case "tyre":
		if entry != nil {
			entry.Compound = e.Tyre.Compound
			entry.StintNumber = e.Tyre.StintNumber
			entry.TyreAgeAtStart = e.Tyre.TyreAgeAtStart
			entry.StintStartLap = e.Tyre.LapStart
			entry.TyreAge = e.Tyre.TyreAgeAtStart
			s.stintStartLap[driver] = e.Tyre.LapStart
			s.tyreAgeAtStart[driver] = e.Tyre.TyreAgeAtStart
		}
	case "weather":
		if e.Weather != nil {
			weather := *e.Weather
			s.snapshot.Weather = &weather
		}
	}
}

func cloneSnapshot(snapshot Snapshot) Snapshot {
	copy := snapshot
	copy.Drivers = make([]Entry, len(snapshot.Drivers))
	for i, driver := range snapshot.Drivers {
		copy.Drivers[i] = cloneEntry(driver)
	}
	if snapshot.Banner != nil {
		banner := *snapshot.Banner
		copy.Banner = &banner
	}
	if snapshot.Weather != nil {
		weather := *snapshot.Weather
		copy.Weather = &weather
	}
	return copy
}

func cloneEntry(entry Entry) Entry {
	copy := entry
	copy.PositionHistory = append([]PositionPoint(nil), entry.PositionHistory...)
	return copy
}

func (s *State) SetSessionInfo(cache Cache) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshot.Year = cache.Year
	s.snapshot.SessionName = cache.SessionName
	s.snapshot.MeetingName = cache.MeetingName
	s.snapshot.OfficialName = cache.OfficialName
	s.snapshot.Location = cache.Location
	s.snapshot.CountryName = cache.CountryName
	s.snapshot.CircuitName = cache.CircuitName
	for _, event := range cache.Events {
		if event.SessionTimeMS > s.snapshot.DurationMS {
			s.snapshot.DurationMS = event.SessionTimeMS
		}
	}
}

func (s *State) SetInitialStints(stints []Stint) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, stint := range stints {
		if stint.StintNumber != 1 {
			continue
		}
		entry := s.byNumber[stint.DriverNumber]
		if entry == nil {
			continue
		}
		entry.Compound = stint.Compound
		entry.StintNumber = stint.StintNumber
		entry.StintStartLap = stint.LapStart
		entry.TyreAgeAtStart = stint.TyreAgeAtStart
		entry.TyreAge = stint.TyreAgeAtStart
		s.stintStartLap[stint.DriverNumber] = stint.LapStart
		s.tyreAgeAtStart[stint.DriverNumber] = stint.TyreAgeAtStart
	}
}
func (s *State) SetInitialWeather(events []Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, event := range events {
		if event.Kind == "weather" && event.Weather != nil {
			weather := *event.Weather
			s.snapshot.Weather = &weather
			return
		}
	}
}
func (s *State) SetStartingPositions(events []Event) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := make(map[int]bool, len(s.byNumber))
	for _, event := range events {
		if event.Kind != "position" || event.Position == nil || seen[event.Position.DriverNumber] {
			continue
		}
		entry := s.byNumber[event.Position.DriverNumber]
		if entry == nil {
			continue
		}
		seen[event.Position.DriverNumber] = true
		entry.Position = event.Position.Position
		s.recordPosition(event.Position.DriverNumber, event.Position.Position)
	}
	return len(seen)
}
func (s *State) recordPosition(driver, position int) {
	if position <= 0 {
		return
	}
	entry := s.byNumber[driver]
	if entry == nil {
		return
	}
	lap := s.currentLap[driver]
	if n := len(entry.PositionHistory); n > 0 && entry.PositionHistory[n-1].Lap == lap {
		entry.PositionHistory[n-1].Position = position
		return
	}
	entry.PositionHistory = append(entry.PositionHistory, PositionPoint{Lap: lap, Position: position})
}
func (s *State) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := cloneSnapshot(s.snapshot)
	out.Drivers = make([]Entry, 0, len(s.byNumber))
	for _, d := range s.byNumber {
		out.Drivers = append(out.Drivers, cloneEntry(*d))
	}
	sort.Slice(out.Drivers, func(i, j int) bool {
		a, b := out.Drivers[i], out.Drivers[j]
		if a.Position != b.Position {
			if a.Position == 0 {
				return false
			}
			if b.Position == 0 {
				return true
			}
			return a.Position < b.Position
		}
		return a.Number < b.Number
	})
	return out
}

func Normalize(cache *Cache, raw map[string][]map[string]any) error {
	var base time.Time
	for _, group := range []string{"position", "intervals", "laps", "pit", "race_control", "weather"} {
		for _, r := range raw[group] {
			t, ok := parseDate(r["date"])
			if !ok && group == "laps" {
				t, ok = parseDate(r["date_start"])
			}
			if ok && (base.IsZero() || t.Before(base)) {
				base = t
			}
		}
	}
	if base.IsZero() {
		base = cache.SessionStart
	}
	if base.IsZero() {
		return fmt.Errorf("session has no timestamp data")
	}
	cache.SessionStart = base
	lapStartTimes := make(map[[2]int]int64)
	for _, group := range []string{"position", "intervals", "laps", "pit", "race_control", "weather"} {
		for _, r := range raw[group] {
			t, ok := parseDate(r["date"])
			if !ok && group == "laps" {
				t, ok = parseDate(r["date_start"])
			}
			if !ok {
				continue
			}
			ms := t.Sub(base).Milliseconds()
			if ms < 0 {
				ms = 0
			}
			n := integer(r["driver_number"])
			if group == "laps" {
				lapNumber := integer(r["lap_number"])
				lapStartTimes[[2]int{n, lapNumber}] = ms
				ms += int64(number(r["lap_duration"]) * 1000)
			}
			kind := group
			if kind == "intervals" {
				kind = "interval"
			} else if kind == "laps" {
				kind = "lap"
			}
			e := Event{SessionTimeMS: ms, Kind: kind}
			switch group {
			case "position":
				e.Position = &Position{n, integer(r["position"])}
			case "intervals":
				e.Interval = &Interval{n, r["gap_to_leader"], r["interval"]}
			case "laps":
				e.Lap = &Lap{DriverNumber: n, LapNumber: integer(r["lap_number"]), LapDuration: number(r["lap_duration"]), DurationSector1: number(r["duration_sector_1"]), DurationSector2: number(r["duration_sector_2"]), DurationSector3: number(r["duration_sector_3"])}
			case "pit":
				duration := number(r["stop_duration"])
				if duration == 0 {
					duration = number(r["pit_duration"])
				}
				e.Pit = &Pit{n, integer(r["lap_number"]), duration}
			case "race_control":
				e.RaceControl = &RaceControl{stringValue(r["category"]), stringValue(r["flag"]), stringValue(r["message"])}
			case "weather":
				weather := Weather{AirTemperature: number(r["air_temperature"]), TrackTemperature: number(r["track_temperature"]), WindDirection: integer(r["wind_direction"]), WindSpeed: number(r["wind_speed"]), Rainfall: boolean(r["rainfall"])}
				e.Weather = &weather
				cache.Weather = append(cache.Weather, weather)
			}
			cache.Events = append(cache.Events, e)
		}
	}
	for _, stint := range cache.Stints {
		key := [2]int{stint.DriverNumber, stint.LapStart}
		sessionTime, ok := lapStartTimes[key]
		if !ok && stint.StintNumber == 1 {
			sessionTime, ok = 0, true
		}
		if !ok {
			continue
		}
		cache.Events = append(cache.Events, Event{SessionTimeMS: sessionTime, Kind: "tyre", Tyre: &TyreChange{DriverNumber: stint.DriverNumber, StintNumber: stint.StintNumber, LapStart: stint.LapStart, LapEnd: stint.LapEnd, Compound: stint.Compound, TyreAgeAtStart: stint.TyreAgeAtStart}})
	}
	sort.SliceStable(cache.Events, func(i, j int) bool { return cache.Events[i].SessionTimeMS < cache.Events[j].SessionTimeMS })
	return nil
}
func boolean(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case int:
		return x != 0
	case string:
		return x == "true" || x == "1"
	default:
		return false
	}
}
func parseDate(v any) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, stringValue(v))
	return t, err == nil
}
func integer(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case json.Number:
		i, _ := x.Int64()
		return int(i)
	case int:
		return x
	}
	return 0
}
func number(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case json.Number:
		f, _ := x.Float64()
		return f
	}
	return 0
}
func stringValue(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}
