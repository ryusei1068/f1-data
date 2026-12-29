package timing

import (
	"context"
	"reflect"
	"strings"
	"testing"

	timingv1 "f1-data/gen/timingv1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestTimingEventProtoRoundTrip(t *testing.T) {
	tests := []struct {
		name  string
		event Event
	}{
		{name: "position", event: Event{SessionTimeMS: 100, Kind: "position", Position: &Position{DriverNumber: 1, Position: 2}}},
		{name: "interval", event: Event{SessionTimeMS: 200, Kind: "interval", Interval: &Interval{DriverNumber: 2, GapToLeader: "1.25", Interval: "0.5"}}},
		{name: "lap", event: Event{SessionTimeMS: 300, Kind: "lap", Lap: &Lap{DriverNumber: 3, LapNumber: 4, LapDuration: 91.234, DurationSector1: 30.1, DurationSector2: 30.2, DurationSector3: 30.934}}},
		{name: "pit", event: Event{SessionTimeMS: 400, Kind: "pit", Pit: &Pit{DriverNumber: 4, LapNumber: 5, PitDuration: 2.7}}},
		{name: "race control", event: Event{SessionTimeMS: 500, Kind: "race_control", RaceControl: &RaceControl{Category: "Flag", Flag: "YELLOW", Message: "Caution"}}},
		{name: "tyre", event: Event{SessionTimeMS: 600, Kind: "tyre", Tyre: &TyreChange{DriverNumber: 5, StintNumber: 2, LapStart: 8, LapEnd: 15, Compound: "C5", TyreAgeAtStart: 1}}},
		{name: "weather", event: Event{SessionTimeMS: 700, Kind: "weather", Weather: &Weather{AirTemperature: 25.5, TrackTemperature: 39.2, WindDirection: 270, WindSpeed: 3.2, Rainfall: true}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := EventFromProto(EventToProto(test.event))
			if err != nil {
				t.Fatalf("EventFromProto() error = %v", err)
			}
			if !reflect.DeepEqual(got, test.event) {
				t.Errorf("round trip = %#v, want %#v", got, test.event)
			}
		})
	}
}

func TestEventFromProtoRejectsMissingPayload(t *testing.T) {
	_, err := EventFromProto(&timingv1.TimingEvent{SessionTimeMs: 12})
	if err == nil || !strings.Contains(err.Error(), "payload is missing") {
		t.Errorf("EventFromProto() error = %v, want missing payload", err)
	}
}

func TestSnapshotProtoRoundTrip(t *testing.T) {
	want := Snapshot{
		SessionKey: "9839", SessionTimeMS: 1234, DurationMS: 9000, Events: 42,
		Year: 2025, SessionName: "Race", MeetingName: "Bahrain Grand Prix",
		OfficialName: "FORMULA 1 BAHRAIN GRAND PRIX 2025", Location: "Sakhir",
		CountryName: "Bahrain", CircuitName: "Bahrain International Circuit",
		Banner:  &RaceControl{Category: "Flag", Flag: "YELLOW", Message: "Caution"},
		Weather: &Weather{AirTemperature: 27, TrackTemperature: 36.5, WindDirection: 180, WindSpeed: 2.1, Rainfall: true},
		Drivers: []Entry{{
			Number: 1, Acronym: "AAA", Team: "Team A", Color: "FF0000", Position: 1,
			Gap: "0.0", Interval: "—", LastLap: 92.1, BestLap: 91.8, PitCount: 1,
			Compound: "C5", TyreAge: 4, StintNumber: 2, StintStartLap: 6, TyreAgeAtStart: 1,
			Sector1: 30.1, Sector2: 30.2, Sector3: 31.5,
			PositionHistory: []PositionPoint{{Lap: 0, Position: 2}, {Lap: 1, Position: 1}},
		}},
	}
	got := SnapshotFromProto(SnapshotToProto(want))
	if !reflect.DeepEqual(got, want) {
		t.Errorf("snapshot round trip = %#v, want %#v", got, want)
	}
}

func TestTimingServiceStartSeekAndSnapshotAt(t *testing.T) {
	cache := Cache{
		SessionKey: "session-1",
		Drivers:    []Driver{{Number: 1, Acronym: "AAA"}, {Number: 2, Acronym: "BBB"}},
		Events: []Event{
			{SessionTimeMS: 0, Kind: "position", Position: &Position{DriverNumber: 1, Position: 2}},
			{SessionTimeMS: 0, Kind: "position", Position: &Position{DriverNumber: 2, Position: 1}},
			{SessionTimeMS: 500, Kind: "weather", Weather: &Weather{AirTemperature: 24}},
			{SessionTimeMS: 1000, Kind: "position", Position: &Position{DriverNumber: 1, Position: 1}},
			{SessionTimeMS: 2000, Kind: "lap", Lap: &Lap{DriverNumber: 1, LapNumber: 1, LapDuration: 90}},
		},
	}
	state := NewState(cache.SessionKey, cache.Drivers)
	state.SetSessionInfo(cache)
	var seekCalls int
	var soughtFrom int64
	service := NewTimingService(cache, state, 0, func(from int64, snapshot Snapshot) {
		seekCalls++
		soughtFrom = from
		state.Replace(snapshot)
	})

	if _, err := service.SeekReplay(context.Background(), &timingv1.SeekReplayRequest{SessionKey: cache.SessionKey}); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("SeekReplay before start code = %s, want FailedPrecondition (err %v)", status.Code(err), err)
	}
	if _, err := service.StartReplay(context.Background(), &timingv1.StartReplayRequest{SessionKey: "wrong"}); status.Code(err) != codes.NotFound {
		t.Fatalf("StartReplay wrong session code = %s, want NotFound", status.Code(err))
	}
	if response, err := service.StartReplay(context.Background(), &timingv1.StartReplayRequest{SessionKey: cache.SessionKey}); err != nil || !response.GetStarted() {
		t.Fatalf("StartReplay() = (%v, %v), want started", response, err)
	}
	if seekCalls != 1 || soughtFrom != 0 {
		t.Fatalf("start callback calls=%d from=%d, want 1 call from 0", seekCalls, soughtFrom)
	}
	if snapshot, err := service.GetSnapshot(context.Background(), &timingv1.SnapshotRequest{SessionKey: "wrong"}); status.Code(err) != codes.NotFound || snapshot != nil {
		t.Fatalf("GetSnapshot wrong session = (%v, %v), want NotFound", snapshot, err)
	}

	response, err := service.SeekReplay(context.Background(), &timingv1.SeekReplayRequest{SessionKey: cache.SessionKey, SessionTimeMs: 1500})
	if err != nil {
		t.Fatalf("SeekReplay() error = %v", err)
	}
	if response.GetSessionTimeMs() != 1000 || response.GetDurationMs() != 2000 {
		t.Errorf("seek snapshot time/duration = %d/%d, want 1000/2000", response.GetSessionTimeMs(), response.GetDurationMs())
	}
	if response.GetDrivers()[0].GetPosition() != 1 || response.GetWeather().GetAirTemperature() != 24 {
		t.Errorf("seek snapshot did not restore events through target: %+v", response)
	}
	if seekCalls != 2 || soughtFrom != 1000 {
		t.Errorf("seek callback calls=%d from=%d, want 2 calls and from 1000", seekCalls, soughtFrom)
	}

	response, err = service.SeekReplay(context.Background(), &timingv1.SeekReplayRequest{SessionKey: cache.SessionKey, SessionTimeMs: 9000})
	if err != nil {
		t.Fatalf("SeekReplay() beyond duration error = %v", err)
	}
	if response.GetSessionTimeMs() != 2000 {
		t.Errorf("seek beyond duration stopped at %d, want 2000", response.GetSessionTimeMs())
	}
}

func TestTimingServiceRejectsUnknownSession(t *testing.T) {
	service := NewTimingService(Cache{SessionKey: "expected"}, NewState("expected", nil), 0, nil)
	if _, err := service.GetSnapshot(context.Background(), &timingv1.SnapshotRequest{SessionKey: "other"}); status.Code(err) != codes.NotFound {
		t.Errorf("GetSnapshot code = %s, want NotFound", status.Code(err))
	}
	if _, err := service.SeekReplay(context.Background(), &timingv1.SeekReplayRequest{SessionKey: "other"}); status.Code(err) != codes.NotFound {
		t.Errorf("SeekReplay code = %s, want NotFound", status.Code(err))
	}
}
