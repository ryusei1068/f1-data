package main

import (
	"context"
	"flag"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	timingv1 "f1-data/gen/timingv1"
	"f1-data/internal/timing"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

func main() {
	timingd := flag.String("timingd", "127.0.0.1:50051", "timingd gRPC address")
	listen := flag.String("listen", ":8080", "HTTP/WebSocket listen address")
	staticDir := flag.String("web", "web", "static web directory")
	flag.Parse()

	conn, err := grpc.NewClient(*timingd, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close()
	client := timingv1.NewTimingServiceClient(conn)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	snapshot, err := client.GetSnapshot(ctx, &timingv1.SnapshotRequest{})
	if err != nil {
		log.Fatalf("get timing snapshot from %s: %v", *timingd, err)
	}
	state := timing.Restore(timing.SnapshotFromProto(snapshot))
	log.Printf("[gateway] connected to timingd session=%s initial_events=%d drivers=%d", snapshot.GetSessionKey(), snapshot.GetEvents(), len(snapshot.GetDrivers()))
	streams := &subscriptionManager{client: client, state: state, parent: ctx}
	streams.Restart(timing.SnapshotFromProto(snapshot))

	startReplay := func(startCtx context.Context) error {
		current := state.Snapshot()
		_, startErr := client.StartReplay(startCtx, &timingv1.StartReplayRequest{SessionKey: current.SessionKey})
		if startErr != nil {
			log.Printf("[gateway] StartReplay failed session=%s err=%v", current.SessionKey, startErr)
		} else {
			log.Printf("[gateway] StartReplay accepted session=%s", current.SessionKey)
		}
		return startErr
	}
	seekReplay := func(seekCtx context.Context, sessionTimeMS int64) (timing.Snapshot, error) {
		current := state.Snapshot()
		response, seekErr := client.SeekReplay(seekCtx, &timingv1.SeekReplayRequest{SessionKey: current.SessionKey, SessionTimeMs: sessionTimeMS})
		if seekErr != nil {
			log.Printf("[gateway] SeekReplay failed session=%s target_ms=%d err=%v", current.SessionKey, sessionTimeMS, seekErr)
			return timing.Snapshot{}, seekErr
		}
		seekSnapshot := timing.SnapshotFromProto(response)
		streams.Restart(seekSnapshot)
		log.Printf("[gateway] SeekReplay accepted target_ms=%d actual_ms=%d", sessionTimeMS, seekSnapshot.SessionTimeMS)
		return seekSnapshot, nil
	}
	server := &http.Server{Addr: *listen, Handler: timing.WebHandler(*staticDir, state, startReplay, seekReplay), ReadHeaderTimeout: 5 * time.Second}
	displayAddr := *listen
	if strings.HasPrefix(displayAddr, ":") {
		displayAddr = "localhost" + displayAddr
	}
	log.Printf("gateway listening on http://%s (timingd %s)", displayAddr, *timingd)
	log.Fatal(server.ListenAndServe())
}

type subscriptionManager struct {
	client timingv1.TimingServiceClient
	state  *timing.State
	parent context.Context
	mu     sync.Mutex
	cancel context.CancelFunc
}

func (m *subscriptionManager) Restart(snapshot timing.Snapshot) {
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
	}
	streamCtx, cancel := context.WithCancel(m.parent)
	m.cancel = cancel
	m.state.Replace(snapshot)
	go m.run(streamCtx, snapshot)
	m.mu.Unlock()
}

func (m *subscriptionManager) run(ctx context.Context, snapshot timing.Snapshot) {
	current := snapshot
	for ctx.Err() == nil {
		log.Printf("[gateway] Subscribe opening session=%s from_ms=%d", current.SessionKey, current.SessionTimeMS)
		stream, err := m.client.Subscribe(ctx, &timingv1.SubscribeRequest{SessionKey: current.SessionKey, FromSessionTimeMs: current.SessionTimeMS})
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Printf("[gateway] Subscribe failed: %v", err)
			if !m.refresh(ctx, &current) {
				wait(ctx)
			}
			continue
		}
		received := 0
		lastProgressLog := time.Now()
		for {
			message, recvErr := stream.Recv()
			if recvErr != nil {
				if recvErr == io.EOF {
					log.Printf("[gateway] Subscribe completed events=%d", received)
					return
				}
				if ctx.Err() != nil {
					return
				}
				log.Printf("[gateway] Subscribe interrupted events=%d err=%v", received, recvErr)
				break
			}
			event, convertErr := timing.EventFromProto(message)
			if convertErr != nil {
				log.Printf("[gateway] invalid timing event: %v", convertErr)
				continue
			}
			m.state.Apply(event)
			received++
			if received == 1 {
				log.Printf("[gateway] first event kind=%s session_time_ms=%d", event.Kind, event.SessionTimeMS)
				lastProgressLog = time.Now()
			}
			if time.Since(lastProgressLog) >= 10*time.Second {
				log.Printf("[gateway] stream progress events=%d session_time_ms=%d", received, event.SessionTimeMS)
				lastProgressLog = time.Now()
			}
		}
		if !m.refresh(ctx, &current) {
			wait(ctx)
		}
	}
}

func (m *subscriptionManager) refresh(ctx context.Context, current *timing.Snapshot) bool {
	response, err := m.client.GetSnapshot(ctx, &timingv1.SnapshotRequest{})
	if err != nil {
		log.Printf("[gateway] snapshot refresh failed: %v", err)
		return false
	}
	*current = timing.SnapshotFromProto(response)
	m.state.Replace(*current)
	return true
}

func wait(ctx context.Context) {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}
