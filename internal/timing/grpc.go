package timing

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	timingv1 "f1-data/gen/timingv1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type TimingService struct {
	timingv1.UnimplementedTimingServiceServer
	Cache   Cache
	State   *State
	Speed   float64
	OnSeek  func(int64, Snapshot)
	started chan struct{}
	start   sync.Once
}

func NewTimingService(cache Cache, state *State, speed float64, onSeek func(int64, Snapshot)) *TimingService {
	return &TimingService{Cache: cache, State: state, Speed: speed, OnSeek: onSeek, started: make(chan struct{})}
}

func (s *TimingService) StartReplay(_ context.Context, req *timingv1.StartReplayRequest) (*timingv1.StartReplayResponse, error) {
	if req.GetSessionKey() != "" && req.GetSessionKey() != s.Cache.SessionKey {
		return nil, status.Errorf(codes.NotFound, "session %s not found", req.GetSessionKey())
	}
	alreadyStarted := false
	select {
	case <-s.started:
		alreadyStarted = true
	default:
	}
	s.start.Do(func() {
		snapshot := s.SnapshotAt(0)
		if s.OnSeek != nil {
			s.OnSeek(0, snapshot)
		} else {
			s.State.Replace(snapshot)
		}
		close(s.started)
	})
	log.Printf("[timingd] StartReplay session=%s already_started=%t", s.Cache.SessionKey, alreadyStarted)
	return &timingv1.StartReplayResponse{Started: true}, nil
}

func (s *TimingService) GetSnapshot(_ context.Context, req *timingv1.SnapshotRequest) (*timingv1.TimingSnapshot, error) {
	if req.GetSessionKey() != "" && req.GetSessionKey() != s.Cache.SessionKey {
		return nil, status.Errorf(codes.NotFound, "session %s not found", req.GetSessionKey())
	}
	return SnapshotToProto(s.State.Snapshot()), nil
}

func (s *TimingService) SnapshotAt(sessionTimeMS int64) Snapshot {
	if sessionTimeMS < 0 {
		sessionTimeMS = 0
	}
	if sessionTimeMS > s.State.Snapshot().DurationMS {
		sessionTimeMS = s.State.Snapshot().DurationMS
	}
	state := NewState(s.Cache.SessionKey, s.Cache.Drivers)
	state.SetSessionInfo(s.Cache)
	state.SetInitialStints(s.Cache.Stints)
	state.SetInitialWeather(s.Cache.Events)
	state.SetStartingPositions(s.Cache.Events)
	for _, event := range s.Cache.Events {
		if event.SessionTimeMS > sessionTimeMS {
			break
		}
		state.Apply(event)
	}
	return state.Snapshot()
}

func (s *TimingService) SeekReplay(_ context.Context, req *timingv1.SeekReplayRequest) (*timingv1.TimingSnapshot, error) {
	if req.GetSessionKey() != "" && req.GetSessionKey() != s.Cache.SessionKey {
		return nil, status.Errorf(codes.NotFound, "session %s not found", req.GetSessionKey())
	}
	select {
	case <-s.started:
	default:
		return nil, status.Error(codes.FailedPrecondition, "replay has not started")
	}
	snapshot := s.SnapshotAt(req.GetSessionTimeMs())
	if s.OnSeek != nil {
		s.OnSeek(snapshot.SessionTimeMS, snapshot)
	} else {
		s.State.Replace(snapshot)
	}
	log.Printf("[timingd] SeekReplay session=%s requested_ms=%d actual_ms=%d", s.Cache.SessionKey, req.GetSessionTimeMs(), snapshot.SessionTimeMS)
	return SnapshotToProto(snapshot), nil
}

func (s *TimingService) Subscribe(req *timingv1.SubscribeRequest, stream grpc.ServerStreamingServer[timingv1.TimingEvent]) (retErr error) {
	if req.GetSessionKey() != "" && req.GetSessionKey() != s.Cache.SessionKey {
		return status.Errorf(codes.NotFound, "session %s not found", req.GetSessionKey())
	}
	startedAt := time.Now()
	sent := 0
	log.Printf("[timingd] Subscribe waiting session=%s from_ms=%d", s.Cache.SessionKey, req.GetFromSessionTimeMs())
	defer func() {
		log.Printf("[timingd] Subscribe ended session=%s sent=%d elapsed=%s err=%v", s.Cache.SessionKey, sent, time.Since(startedAt).Round(time.Millisecond), retErr)
	}()
	select {
	case <-stream.Context().Done():
		return stream.Context().Err()
	case <-s.started:
	}
	var previous int64
	started := false
	for _, event := range s.Cache.Events {
		from := req.GetFromSessionTimeMs()
		if event.SessionTimeMS < from || (from > 0 && event.SessionTimeMS == from) {
			previous = event.SessionTimeMS
			continue
		}
		if started && s.Speed > 0 && event.SessionTimeMS > previous {
			timer := time.NewTimer(time.Duration(float64(event.SessionTimeMS-previous)/s.Speed) * time.Millisecond)
			select {
			case <-stream.Context().Done():
				timer.Stop()
				return stream.Context().Err()
			case <-timer.C:
			}
		}
		if err := stream.Send(EventToProto(event)); err != nil {
			return err
		}
		sent++
		if sent == 1 {
			log.Printf("[timingd] Subscribe first event session=%s session_time_ms=%d kind=%s", s.Cache.SessionKey, event.SessionTimeMS, event.Kind)
		}
		previous, started = event.SessionTimeMS, true
	}
	return nil
}

func EventToProto(event Event) *timingv1.TimingEvent {
	out := &timingv1.TimingEvent{SessionTimeMs: event.SessionTimeMS}
	switch event.Kind {
	case "position":
		out.Payload = &timingv1.TimingEvent_Position{Position: &timingv1.PositionUpdate{DriverNumber: int32(event.Position.DriverNumber), Position: int32(event.Position.Position)}}
	case "interval", "intervals":
		out.Payload = &timingv1.TimingEvent_Interval{Interval: &timingv1.IntervalUpdate{DriverNumber: int32(event.Interval.DriverNumber), GapToLeader: formatValue(event.Interval.GapToLeader), Interval: formatValue(event.Interval.Interval)}}
	case "lap", "laps":
		out.Payload = &timingv1.TimingEvent_Lap{Lap: &timingv1.LapCompleted{DriverNumber: int32(event.Lap.DriverNumber), LapNumber: int32(event.Lap.LapNumber), LapDuration: event.Lap.LapDuration, DurationSector1: event.Lap.DurationSector1, DurationSector2: event.Lap.DurationSector2, DurationSector3: event.Lap.DurationSector3}}
	case "pit":
		out.Payload = &timingv1.TimingEvent_Pit{Pit: &timingv1.PitStop{DriverNumber: int32(event.Pit.DriverNumber), LapNumber: int32(event.Pit.LapNumber), PitDuration: event.Pit.PitDuration}}
	case "race_control":
		out.Payload = &timingv1.TimingEvent_RaceControl{RaceControl: &timingv1.RaceControl{Category: event.RaceControl.Category, Flag: event.RaceControl.Flag, Message: event.RaceControl.Message}}
	case "tyre":
		out.Payload = &timingv1.TimingEvent_Tyre{Tyre: &timingv1.TyreChange{DriverNumber: int32(event.Tyre.DriverNumber), StintNumber: int32(event.Tyre.StintNumber), LapStart: int32(event.Tyre.LapStart), LapEnd: int32(event.Tyre.LapEnd), Compound: event.Tyre.Compound, TyreAgeAtStart: int32(event.Tyre.TyreAgeAtStart)}}
	case "weather":
		out.Payload = &timingv1.TimingEvent_Weather{Weather: weatherToProto(event.Weather)}
	}
	return out
}

func EventFromProto(event *timingv1.TimingEvent) (Event, error) {
	out := Event{SessionTimeMS: event.GetSessionTimeMs()}
	switch payload := event.GetPayload().(type) {
	case *timingv1.TimingEvent_Position:
		out.Kind = "position"
		out.Position = &Position{DriverNumber: int(payload.Position.GetDriverNumber()), Position: int(payload.Position.GetPosition())}
	case *timingv1.TimingEvent_Interval:
		out.Kind = "interval"
		out.Interval = &Interval{DriverNumber: int(payload.Interval.GetDriverNumber()), GapToLeader: payload.Interval.GetGapToLeader(), Interval: payload.Interval.GetInterval()}
	case *timingv1.TimingEvent_Lap:
		out.Kind = "lap"
		out.Lap = &Lap{DriverNumber: int(payload.Lap.GetDriverNumber()), LapNumber: int(payload.Lap.GetLapNumber()), LapDuration: payload.Lap.GetLapDuration(), DurationSector1: payload.Lap.GetDurationSector1(), DurationSector2: payload.Lap.GetDurationSector2(), DurationSector3: payload.Lap.GetDurationSector3()}
	case *timingv1.TimingEvent_Pit:
		out.Kind = "pit"
		out.Pit = &Pit{DriverNumber: int(payload.Pit.GetDriverNumber()), LapNumber: int(payload.Pit.GetLapNumber()), PitDuration: payload.Pit.GetPitDuration()}
	case *timingv1.TimingEvent_RaceControl:
		out.Kind = "race_control"
		out.RaceControl = &RaceControl{Category: payload.RaceControl.GetCategory(), Flag: payload.RaceControl.GetFlag(), Message: payload.RaceControl.GetMessage()}
	case *timingv1.TimingEvent_Tyre:
		out.Kind = "tyre"
		out.Tyre = &TyreChange{DriverNumber: int(payload.Tyre.GetDriverNumber()), StintNumber: int(payload.Tyre.GetStintNumber()), LapStart: int(payload.Tyre.GetLapStart()), LapEnd: int(payload.Tyre.GetLapEnd()), Compound: payload.Tyre.GetCompound(), TyreAgeAtStart: int(payload.Tyre.GetTyreAgeAtStart())}
	case *timingv1.TimingEvent_Weather:
		out.Kind = "weather"
		out.Weather = weatherFromProto(payload.Weather)
	default:
		return Event{}, fmt.Errorf("event payload is missing")
	}
	return out, nil
}

func SnapshotToProto(snapshot Snapshot) *timingv1.TimingSnapshot {
	out := &timingv1.TimingSnapshot{SessionKey: snapshot.SessionKey, SessionTimeMs: snapshot.SessionTimeMS, Events: int32(snapshot.Events), Year: int32(snapshot.Year), SessionName: snapshot.SessionName, MeetingName: snapshot.MeetingName, MeetingOfficialName: snapshot.OfficialName, Location: snapshot.Location, CountryName: snapshot.CountryName, CircuitName: snapshot.CircuitName, DurationMs: snapshot.DurationMS}
	for _, driver := range snapshot.Drivers {
		state := &timingv1.DriverState{DriverNumber: int32(driver.Number), Acronym: driver.Acronym, TeamName: driver.Team, TeamColour: driver.Color, Position: int32(driver.Position), GapToLeader: formatValue(driver.Gap), Interval: formatValue(driver.Interval), LastLap: driver.LastLap, BestLap: driver.BestLap, PitCount: int32(driver.PitCount), Compound: driver.Compound, TyreAge: int32(driver.TyreAge), StintNumber: int32(driver.StintNumber), StintStartLap: int32(driver.StintStartLap), TyreAgeAtStart: int32(driver.TyreAgeAtStart), Sector1: driver.Sector1, Sector2: driver.Sector2, Sector3: driver.Sector3}
		for _, point := range driver.PositionHistory {
			state.PositionHistory = append(state.PositionHistory, &timingv1.PositionPoint{Lap: int32(point.Lap), Position: int32(point.Position)})
		}
		out.Drivers = append(out.Drivers, state)
	}
	if snapshot.Banner != nil {
		out.Banner = &timingv1.RaceControl{Category: snapshot.Banner.Category, Flag: snapshot.Banner.Flag, Message: snapshot.Banner.Message}
	}
	if snapshot.Weather != nil {
		out.Weather = weatherToProto(snapshot.Weather)
	}
	return out
}

func SnapshotFromProto(snapshot *timingv1.TimingSnapshot) Snapshot {
	out := Snapshot{SessionKey: snapshot.GetSessionKey(), SessionTimeMS: snapshot.GetSessionTimeMs(), DurationMS: snapshot.GetDurationMs(), Events: int(snapshot.GetEvents()), Year: int(snapshot.GetYear()), SessionName: snapshot.GetSessionName(), MeetingName: snapshot.GetMeetingName(), OfficialName: snapshot.GetMeetingOfficialName(), Location: snapshot.GetLocation(), CountryName: snapshot.GetCountryName(), CircuitName: snapshot.GetCircuitName()}
	for _, driver := range snapshot.GetDrivers() {
		entry := Entry{Number: int(driver.GetDriverNumber()), Acronym: driver.GetAcronym(), Team: driver.GetTeamName(), Color: driver.GetTeamColour(), Position: int(driver.GetPosition()), Gap: driver.GetGapToLeader(), Interval: driver.GetInterval(), LastLap: driver.GetLastLap(), BestLap: driver.GetBestLap(), PitCount: int(driver.GetPitCount()), Compound: driver.GetCompound(), TyreAge: int(driver.GetTyreAge()), StintNumber: int(driver.GetStintNumber()), StintStartLap: int(driver.GetStintStartLap()), TyreAgeAtStart: int(driver.GetTyreAgeAtStart()), Sector1: driver.GetSector1(), Sector2: driver.GetSector2(), Sector3: driver.GetSector3()}
		for _, point := range driver.GetPositionHistory() {
			entry.PositionHistory = append(entry.PositionHistory, PositionPoint{Lap: int(point.GetLap()), Position: int(point.GetPosition())})
		}
		out.Drivers = append(out.Drivers, entry)
	}
	if banner := snapshot.GetBanner(); banner != nil {
		out.Banner = &RaceControl{Category: banner.GetCategory(), Flag: banner.GetFlag(), Message: banner.GetMessage()}
	}
	if weather := snapshot.GetWeather(); weather != nil {
		out.Weather = weatherFromProto(weather)
	}
	return out
}

func weatherToProto(weather *Weather) *timingv1.WeatherState {
	if weather == nil {
		return nil
	}
	return &timingv1.WeatherState{AirTemperature: weather.AirTemperature, TrackTemperature: weather.TrackTemperature, WindDirection: int32(weather.WindDirection), WindSpeed: weather.WindSpeed, Rainfall: weather.Rainfall}
}

func weatherFromProto(weather *timingv1.WeatherState) *Weather {
	if weather == nil {
		return nil
	}
	return &Weather{AirTemperature: weather.GetAirTemperature(), TrackTemperature: weather.GetTrackTemperature(), WindDirection: int(weather.GetWindDirection()), WindSpeed: weather.GetWindSpeed(), Rainfall: weather.GetRainfall()}
}

func formatValue(value any) string {
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}
