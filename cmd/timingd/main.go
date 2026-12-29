package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	timingv1 "f1-data/gen/timingv1"
	"f1-data/internal/timing"
	"google.golang.org/grpc"
)

func main() {
	cachePath := flag.String("cache", "", "OpenF1 session cache JSON")
	listen := flag.String("listen", ":50051", "gRPC listen address")
	speedName := flag.String("speed", "10x", "replay speed: 1x, 10x, 60x, or burst")
	queueSize := flag.Int("queue", 256, "bounded state update channel capacity")
	flag.Parse()
	if *cachePath == "" {
		log.Fatal("-cache is required")
	}
	cacheBytes, err := os.ReadFile(*cachePath)
	if err != nil {
		log.Fatal(err)
	}
	var cache timing.Cache
	if err := json.Unmarshal(cacheBytes, &cache); err != nil {
		log.Fatal(err)
	}
	if len(cache.Events) == 0 {
		log.Fatal("cache has no events")
	}
	speeds := map[string]float64{"1x": 1, "10x": 10, "60x": 60, "burst": 0}
	speed, ok := speeds[*speedName]
	if !ok {
		log.Fatal("-speed must be 1x, 10x, 60x, or burst")
	}
	kindCounts := make(map[string]int)
	for _, event := range cache.Events {
		kindCounts[event.Kind]++
	}
	log.Printf("[timingd] cache loaded session=%s drivers=%d events=%d kinds=%s", cache.SessionKey, len(cache.Drivers), len(cache.Events), formatCounts(kindCounts))

	state := timing.NewState(cache.SessionKey, cache.Drivers)
	state.SetSessionInfo(cache)
	state.SetInitialStints(cache.Stints)
	state.SetInitialWeather(cache.Events)
	startingDrivers := state.SetStartingPositions(cache.Events)
	log.Printf("[timingd] starting order initialized drivers=%d", startingDrivers)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var replayMu sync.Mutex
	var replayCancel context.CancelFunc
	var replayDone chan struct{}
	onSeek := func(from int64, snapshot timing.Snapshot) {
		replayMu.Lock()
		defer replayMu.Unlock()
		if replayCancel != nil {
			replayCancel()
			<-replayDone
		}
		state.Replace(snapshot)
		replayCtx, stopReplay := context.WithCancel(ctx)
		replayCancel = stopReplay
		replayDone = make(chan struct{})
		log.Printf("[timingd] replay started from_ms=%d", from)
		go func(done chan struct{}) {
			defer close(done)
			events := make(chan timing.Event, *queueSize)
			go replay(replayCtx, cache.Events, events, speed, from)
			processed := 0
			lastSessionTime := from
			lastProgressLog := time.Now()
			for event := range events {
				state.Apply(event)
				processed++
				lastSessionTime = event.SessionTimeMS
				if time.Since(lastProgressLog) >= 5*time.Second {
					log.Printf("[timingd] replay progress session=%s events=%d/%d session_time_ms=%d", cache.SessionKey, processed, len(cache.Events), lastSessionTime)
					lastProgressLog = time.Now()
				}
			}
			log.Printf("[timingd] replay finished session=%s events=%d session_time_ms=%d", cache.SessionKey, processed, lastSessionTime)
			if *speedName == "burst" && from == 0 && len(cache.Results) > 0 {
				if err := timing.VerifyResults(state.Snapshot(), cache.Results); err != nil {
					log.Printf("session_result verification failed: %v", err)
				} else {
					log.Printf("session_result verification passed (%d drivers)", len(cache.Results))
				}
			}
		}(replayDone)
	}

	listener, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	server := grpc.NewServer()
	timingv1.RegisterTimingServiceServer(server, timing.NewTimingService(cache, state, speed, onSeek))
	stopped := make(chan os.Signal, 1)
	signal.Notify(stopped, os.Interrupt, syscall.SIGTERM)
	go func() { <-stopped; cancel(); server.GracefulStop() }()
	log.Printf("timingd gRPC listening on %s (session %s, %s)", *listen, cache.SessionKey, *speedName)
	if err := server.Serve(listener); err != nil {
		log.Fatal(err)
	}
}

func formatCounts(counts map[string]int) string {
	parts := make([]string, 0, len(counts))
	for _, kind := range []string{"position", "interval", "intervals", "lap", "laps", "pit", "race_control", "weather"} {
		if count := counts[kind]; count > 0 {
			parts = append(parts, kind+"="+strconv.Itoa(count))
		}
	}
	return strings.Join(parts, ",")
}

func replay(ctx context.Context, events []timing.Event, out chan<- timing.Event, factor float64, from int64) {
	defer close(out)
	previous := from
	for _, event := range events {
		if event.SessionTimeMS <= from {
			continue
		}
		if factor > 0 && event.SessionTimeMS > previous {
			timer := time.NewTimer(time.Duration(float64(event.SessionTimeMS-previous)/factor) * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
		select {
		case out <- event:
		case <-ctx.Done():
			return
		}
		previous = event.SessionTimeMS
	}
}
