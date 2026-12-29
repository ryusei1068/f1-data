package timing

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestStateApplyAndSnapshot(t *testing.T) {
	state := NewState("9839", []Driver{
		{Number: 1, Acronym: "AAA", Team: "Team A", Color: "FF0000"},
		{Number: 2, Acronym: "BBB", Team: "Team B", Color: "0000FF"},
	})
	state.SetInitialStints([]Stint{{DriverNumber: 1, StintNumber: 1, LapStart: 1, LapEnd: 4, Compound: "C5", TyreAgeAtStart: 2}})
	state.SetStartingPositions([]Event{
		{Kind: "position", Position: &Position{DriverNumber: 1, Position: 2}},
		{Kind: "position", Position: &Position{DriverNumber: 2, Position: 1}},
	})
	state.Apply(Event{SessionTimeMS: 1000, Kind: "position", Position: &Position{DriverNumber: 1, Position: 1}})
	state.Apply(Event{SessionTimeMS: 2000, Kind: "interval", Interval: &Interval{DriverNumber: 1, GapToLeader: 0, Interval: 1.25}})
	state.Apply(Event{SessionTimeMS: 3000, Kind: "lap", Lap: &Lap{
		DriverNumber: 1, LapNumber: 1, LapDuration: 92.5,
		DurationSector1: 30.1, DurationSector2: 31.2, DurationSector3: 31.2,
	}})
	state.Apply(Event{SessionTimeMS: 4000, Kind: "pit", Pit: &Pit{DriverNumber: 1, LapNumber: 1, PitDuration: 2.4}})
	state.Apply(Event{SessionTimeMS: 5000, Kind: "race_control", RaceControl: &RaceControl{Category: "Flag", Flag: "YELLOW", Message: "Yellow flag"}})
	state.Apply(Event{SessionTimeMS: 6000, Kind: "weather", Weather: &Weather{AirTemperature: 25, TrackTemperature: 36, WindDirection: 90, WindSpeed: 3.5}})

	snapshot := state.Snapshot()
	if snapshot.SessionKey != "9839" || snapshot.SessionTimeMS != 6000 {
		t.Fatalf("unexpected snapshot identity/time: %+v", snapshot)
	}
	if len(snapshot.Drivers) != 2 || snapshot.Drivers[0].Number != 1 {
		t.Fatalf("drivers are not sorted by position: %+v", snapshot.Drivers)
	}
	driver := snapshot.Drivers[0]
	if driver.Position != 1 || driver.Gap != 0 || driver.Interval != 1.25 {
		t.Errorf("position/interval state mismatch: %+v", driver)
	}
	if driver.LastLap != 92.5 || driver.BestLap != 92.5 || driver.Sector1 != 30.1 || driver.Sector2 != 31.2 || driver.Sector3 != 31.2 {
		t.Errorf("lap state mismatch: %+v", driver)
	}
	if driver.Compound != "C5" || driver.TyreAge != 3 || driver.PitCount != 1 {
		t.Errorf("tyre/pit state mismatch: %+v", driver)
	}
	if snapshot.Banner == nil || snapshot.Banner.Flag != "YELLOW" {
		t.Errorf("race control banner not applied: %+v", snapshot.Banner)
	}
	if snapshot.Weather == nil || snapshot.Weather.WindDirection != 90 || snapshot.Weather.WindSpeed != 3.5 {
		t.Errorf("weather not applied: %+v", snapshot.Weather)
	}
	wantHistory := []PositionPoint{{Lap: 0, Position: 1}, {Lap: 1, Position: 1}}
	if got := driver.PositionHistory; len(got) != len(wantHistory) || got[0] != wantHistory[0] || got[1] != wantHistory[1] {
		t.Errorf("unexpected position history: got %+v, want %+v", got, wantHistory)
	}
}

func TestStateRecordsPositionsByLap(t *testing.T) {
	state := NewState("test", []Driver{{Number: 1}})
	state.Apply(Event{SessionTimeMS: 1000, Kind: "position", Position: &Position{DriverNumber: 1, Position: 3}})
	state.Apply(Event{SessionTimeMS: 2000, Kind: "lap", Lap: &Lap{DriverNumber: 1, LapNumber: 1, LapDuration: 90}})
	state.Apply(Event{SessionTimeMS: 3000, Kind: "position", Position: &Position{DriverNumber: 1, Position: 2}})
	state.Apply(Event{SessionTimeMS: 4000, Kind: "lap", Lap: &Lap{DriverNumber: 1, LapNumber: 2, LapDuration: 89}})

	history := state.Snapshot().Drivers[0].PositionHistory
	want := []PositionPoint{{Lap: 0, Position: 3}, {Lap: 1, Position: 2}, {Lap: 2, Position: 2}}
	if len(history) != len(want) {
		t.Fatalf("position history length = %d, want %d: %+v", len(history), len(want), history)
	}
	for i := range want {
		if history[i] != want[i] {
			t.Errorf("position history[%d] = %+v, want %+v", i, history[i], want[i])
		}
	}
	if got := state.Snapshot().Drivers[0].BestLap; got != 89 {
		t.Errorf("best lap = %v, want 89", got)
	}
}

func TestStateDropsOutOfOrderDriverUpdateWithoutRewindingSnapshot(t *testing.T) {
	state := NewState("test", []Driver{{Number: 1}})
	state.Apply(Event{SessionTimeMS: 2000, Kind: "position", Position: &Position{DriverNumber: 1, Position: 1}})
	state.Apply(Event{SessionTimeMS: 1000, Kind: "position", Position: &Position{DriverNumber: 1, Position: 4}})

	snapshot := state.Snapshot()
	if got := snapshot.Drivers[0].Position; got != 1 {
		t.Errorf("stale position changed state to %d, want 1", got)
	}
	if snapshot.SessionTimeMS != 2000 {
		t.Errorf("stale event rewound session time to %d, want 2000", snapshot.SessionTimeMS)
	}
	if snapshot.Events != 1 {
		t.Errorf("stale event count = %d, want 1 accepted event", snapshot.Events)
	}

	state = NewState("test", []Driver{{Number: 1}, {Number: 2}})
	state.Apply(Event{SessionTimeMS: 2000, Kind: "position", Position: &Position{DriverNumber: 1, Position: 1}})
	state.Apply(Event{SessionTimeMS: 1000, Kind: "position", Position: &Position{DriverNumber: 2, Position: 2}})
	snapshot = state.Snapshot()
	if snapshot.SessionTimeMS != 2000 || snapshot.Drivers[1].Position != 2 {
		t.Errorf("older update for another driver should apply without rewinding global time: %+v", snapshot)
	}
}

func TestSetStartingPositionsUsesFirstKnownPosition(t *testing.T) {
	state := NewState("test", []Driver{{Number: 1}, {Number: 2}})
	count := state.SetStartingPositions([]Event{
		{Kind: "position", Position: &Position{DriverNumber: 1, Position: 3}},
		{Kind: "position", Position: &Position{DriverNumber: 1, Position: 1}},
		{Kind: "position", Position: &Position{DriverNumber: 99, Position: 2}},
		{Kind: "interval", Interval: &Interval{DriverNumber: 2}},
		{Kind: "position", Position: &Position{DriverNumber: 2, Position: 2}},
	})
	if count != 2 {
		t.Fatalf("initialized %d drivers, want 2", count)
	}
	snapshot := state.Snapshot()
	if snapshot.Drivers[0].Number != 2 || snapshot.Drivers[1].Position != 3 {
		t.Errorf("unexpected starting order: %+v", snapshot.Drivers)
	}
}

func TestSetInitialWeatherCopiesFirstWeather(t *testing.T) {
	state := NewState("test", nil)
	first := &Weather{AirTemperature: 22, Rainfall: true}
	state.SetInitialWeather([]Event{
		{Kind: "position", Position: &Position{DriverNumber: 1}},
		{Kind: "weather", Weather: first},
		{Kind: "weather", Weather: &Weather{AirTemperature: 30}},
	})
	first.AirTemperature = 99
	if got := state.Snapshot().Weather.AirTemperature; got != 22 {
		t.Errorf("initial weather was not copied: got %v", got)
	}
}

func TestStateReplaceAndRestoreDoNotShareDriverSlices(t *testing.T) {
	original := Snapshot{
		SessionKey: "test", SessionTimeMS: 500,
		Drivers: []Entry{{Number: 1, Position: 2, PositionHistory: []PositionPoint{{Lap: 1, Position: 2}}}},
		Banner:  &RaceControl{Flag: "YELLOW"},
		Weather: &Weather{AirTemperature: 22},
	}
	state := Restore(original)
	original.Drivers[0].PositionHistory[0].Position = 9
	original.Banner.Flag = "GREEN"
	original.Weather.AirTemperature = 99
	if got := state.Snapshot().Drivers[0].PositionHistory[0].Position; got != 2 {
		t.Errorf("Restore shares position history storage: got %d", got)
	}
	if snapshot := state.Snapshot(); snapshot.Banner.Flag != "YELLOW" || snapshot.Weather.AirTemperature != 22 {
		t.Errorf("Restore shares snapshot pointers: banner=%+v weather=%+v", snapshot.Banner, snapshot.Weather)
	}
	state = NewState("test", nil)
	replacementInput := Snapshot{
		SessionKey: "test", SessionTimeMS: 500,
		Drivers: []Entry{{Number: 1, PositionHistory: []PositionPoint{{Lap: 1, Position: 2}}}},
		Banner:  &RaceControl{Flag: "YELLOW"},
		Weather: &Weather{AirTemperature: 22},
	}
	state.Replace(replacementInput)
	replacementInput.Drivers[0].PositionHistory[0].Position = 9
	if got := state.Snapshot().Drivers[0].PositionHistory[0].Position; got != 2 {
		t.Errorf("Replace shares position history storage: got %d", got)
	}
	state.Apply(Event{SessionTimeMS: 400, Kind: "position", Position: &Position{DriverNumber: 1, Position: 1}})
	replacement := state.Snapshot()
	replacement.Drivers[0].PositionHistory[0].Position = 8
	replacement.Weather = &Weather{AirTemperature: 12}
	replacement.Banner = &RaceControl{Flag: "RED"}
	if got := state.Snapshot().Drivers[0].PositionHistory[0].Position; got != 2 {
		t.Errorf("Snapshot shares position history storage: got %d", got)
	}
	if snapshot := state.Snapshot(); snapshot.Weather.AirTemperature != 22 || snapshot.Banner.Flag != "YELLOW" {
		t.Errorf("Snapshot shares pointer storage: banner=%+v weather=%+v", snapshot.Banner, snapshot.Weather)
	}

	replacementSnapshot := Snapshot{SessionKey: "test", SessionTimeMS: 800, Drivers: []Entry{{Number: 1, Position: 1}}}
	state.Replace(replacementSnapshot)
	state.Apply(Event{SessionTimeMS: 700, Kind: "position", Position: &Position{DriverNumber: 1, Position: 4}})
	if got := state.Snapshot().Drivers[0].Position; got != 1 {
		t.Errorf("event before replacement snapshot was applied: got position %d", got)
	}
}

func TestNormalizeBuildsSortedEventsAndSessionMetadata(t *testing.T) {
	base := "2025-03-01T12:00:00Z"
	cache := Cache{
		SessionKey: "9839",
		Drivers:    []Driver{{Number: 1}},
		Stints:     []Stint{{DriverNumber: 1, StintNumber: 1, LapStart: 1, LapEnd: 10, Compound: "C5", TyreAgeAtStart: 2}},
	}
	raw := map[string][]map[string]any{
		"position":     {{"date": base, "driver_number": float64(1), "position": float64(2)}},
		"intervals":    {{"date": "2025-03-01T12:00:00.500Z", "driver_number": float64(1), "gap_to_leader": "1.2", "interval": "1.2"}},
		"laps":         {{"date_start": "2025-03-01T12:00:01Z", "driver_number": float64(1), "lap_number": float64(1), "lap_duration": float64(90), "duration_sector_1": float64(30)}},
		"pit":          {{"date": "2025-03-01T12:00:02Z", "driver_number": float64(1), "lap_number": float64(1), "stop_duration": float64(2.5)}},
		"race_control": {{"date": "2025-03-01T12:00:03Z", "category": "Flag", "flag": "YELLOW", "message": "Caution"}},
		"weather":      {{"date": "2025-03-01T12:00:04Z", "air_temperature": float64(24), "track_temperature": float64(35), "wind_direction": float64(180), "wind_speed": float64(2.5), "rainfall": true}},
	}
	if err := Normalize(&cache, raw); err != nil {
		t.Fatalf("Normalize() error = %v", err)
	}
	if !cache.SessionStart.Equal(time.Date(2025, time.March, 1, 12, 0, 0, 0, time.UTC)) {
		t.Errorf("session start = %s", cache.SessionStart)
	}
	if len(cache.Events) != 7 {
		t.Fatalf("event count = %d, want 7", len(cache.Events))
	}
	for i := 1; i < len(cache.Events); i++ {
		if cache.Events[i].SessionTimeMS < cache.Events[i-1].SessionTimeMS {
			t.Fatalf("events are not sorted: %+v", cache.Events)
		}
	}
	if cache.Events[0].Kind != "position" || cache.Events[1].Kind != "interval" {
		t.Errorf("unexpected normalized event order: %+v", cache.Events)
	}
	var foundLap, foundPit, foundTyre, foundWeather bool
	for _, event := range cache.Events {
		switch event.Kind {
		case "lap":
			foundLap = event.SessionTimeMS == 91000 && event.Lap.DurationSector1 == 30
		case "pit":
			foundPit = event.Pit.PitDuration == 2.5
		case "tyre":
			foundTyre = event.SessionTimeMS == 1000 && event.Tyre.Compound == "C5"
		case "weather":
			foundWeather = event.Weather.Rainfall && event.Weather.WindDirection == 180
		}
	}
	if !foundLap || !foundPit || !foundTyre || !foundWeather || len(cache.Weather) != 1 {
		t.Errorf("normalization omitted or changed event data: %+v", cache.Events)
	}
}

func TestNormalizeUsesSessionStartAndRejectsMissingTimestamp(t *testing.T) {
	start := time.Date(2025, time.March, 1, 12, 0, 0, 0, time.UTC)
	cache := Cache{SessionStart: start}
	if err := Normalize(&cache, map[string][]map[string]any{
		"position": {{"date": "invalid", "driver_number": 1, "position": 1}},
	}); err != nil {
		t.Fatalf("Normalize() with cached session start error = %v", err)
	}
	if len(cache.Events) != 0 {
		t.Errorf("invalid timestamps should be skipped, got %d events", len(cache.Events))
	}
	if err := Normalize(&Cache{}, nil); err == nil || !strings.Contains(err.Error(), "session has no timestamp data") {
		t.Errorf("Normalize() error = %v, want missing timestamp error", err)
	}
}

func TestVerifyResults(t *testing.T) {
	snapshot := Snapshot{Drivers: []Entry{{Number: 1, Position: 1}, {Number: 2, Position: 2}}}
	if err := VerifyResults(snapshot, []Result{{DriverNumber: 1, Position: 1}, {DriverNumber: 2, Position: 2}}); err != nil {
		t.Errorf("VerifyResults() unexpected error: %v", err)
	}
	err := VerifyResults(snapshot, []Result{{DriverNumber: 1, Position: 2}})
	if err == nil || !strings.Contains(err.Error(), "driver 1") {
		t.Errorf("VerifyResults() error = %v, want driver mismatch", err)
	}
}

func TestNormalizeAcceptsJSONNumbersAndBooleanForms(t *testing.T) {
	var decoded map[string]any
	if err := json.Unmarshal([]byte(`{"value":3.5}`), &decoded); err != nil {
		t.Fatal(err)
	}
	if got := number(decoded["value"]); got != 3.5 {
		t.Errorf("number(json float) = %v, want 3.5", got)
	}
	if got := integer(float64(4)); got != 4 {
		t.Errorf("integer(float) = %d, want 4", got)
	}
	if !boolean("true") || !boolean("1") || !boolean(float64(1)) || !boolean(1) || boolean("false") {
		t.Errorf("boolean conversion did not handle supported forms")
	}
}
