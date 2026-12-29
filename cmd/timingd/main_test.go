package main

import (
	"context"
	"testing"

	"f1-data/internal/timing"
)

func TestReplayStartsAfterRequestedSessionTime(t *testing.T) {
	events := []timing.Event{
		{SessionTimeMS: 0, Kind: "position", Position: &timing.Position{DriverNumber: 1, Position: 3}},
		{SessionTimeMS: 100, Kind: "position", Position: &timing.Position{DriverNumber: 1, Position: 2}},
		{SessionTimeMS: 100, Kind: "interval", Interval: &timing.Interval{DriverNumber: 1}},
		{SessionTimeMS: 200, Kind: "position", Position: &timing.Position{DriverNumber: 1, Position: 1}},
	}
	out := make(chan timing.Event, len(events))
	replay(context.Background(), events, out, 0, 100)

	var got []timing.Event
	for event := range out {
		got = append(got, event)
	}
	if len(got) != 1 || got[0].SessionTimeMS != 200 || got[0].Position.Position != 1 {
		t.Fatalf("replay after 100ms = %+v, want only event at 200ms", got)
	}
}

func TestReplayCancellationStopsDelayedEvents(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out := make(chan timing.Event, 1)
	replay(ctx, []timing.Event{{
		SessionTimeMS: 1000,
		Kind:          "position",
		Position:      &timing.Position{DriverNumber: 1, Position: 1},
	}}, out, 1, 0)

	if event, ok := <-out; ok {
		t.Fatalf("replay sent event after cancellation: %+v", event)
	}
}

func TestFormatCountsUsesStableKnownKindOrder(t *testing.T) {
	got := formatCounts(map[string]int{"lap": 3, "position": 1, "unknown": 9, "weather": 2})
	want := "position=1,lap=3,weather=2"
	if got != want {
		t.Errorf("formatCounts() = %q, want %q", got, want)
	}
}
