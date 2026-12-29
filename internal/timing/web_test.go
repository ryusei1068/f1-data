package timing

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebHandlerStartEndpoint(t *testing.T) {
	called := false
	handler := WebHandler(t.TempDir(), NewState("test", nil), func(context.Context) error {
		called = true
		return nil
	}, nil)

	get := httptest.NewRecorder()
	handler.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/api/start", nil))
	if get.Code != http.StatusMethodNotAllowed || get.Header().Get("Allow") != http.MethodPost {
		t.Errorf("GET /api/start = %d, Allow=%q", get.Code, get.Header().Get("Allow"))
	}
	if called {
		t.Fatal("start callback ran for GET")
	}

	post := httptest.NewRecorder()
	handler.ServeHTTP(post, httptest.NewRequest(http.MethodPost, "/api/start", nil))
	if post.Code != http.StatusOK || post.Body.String() != `{"started":true}` || !called {
		t.Errorf("POST /api/start = status %d body %q called=%t", post.Code, post.Body.String(), called)
	}
}

func TestWebHandlerSeekEndpoint(t *testing.T) {
	var gotTarget int64
	state := NewState("test", nil)
	handler := WebHandler(t.TempDir(), state, func(context.Context) error { return nil }, func(_ context.Context, target int64) (Snapshot, error) {
		gotTarget = target
		return Snapshot{SessionKey: "test", SessionTimeMS: target, DurationMS: 5000}, nil
	})

	get := httptest.NewRecorder()
	handler.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/api/seek", nil))
	if get.Code != http.StatusMethodNotAllowed || get.Header().Get("Allow") != http.MethodPost {
		t.Errorf("GET /api/seek = %d, Allow=%q", get.Code, get.Header().Get("Allow"))
	}

	badRequest := httptest.NewRecorder()
	handler.ServeHTTP(badRequest, httptest.NewRequest(http.MethodPost, "/api/seek", strings.NewReader("{")))
	if badRequest.Code != http.StatusBadRequest {
		t.Errorf("invalid JSON status = %d, want 400", badRequest.Code)
	}

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/seek", strings.NewReader(`{"session_time_ms":3210}`)))
	if response.Code != http.StatusOK || gotTarget != 3210 {
		t.Fatalf("seek response status=%d target=%d, want 200 and 3210", response.Code, gotTarget)
	}
	if response.Header().Get("Content-Type") != "application/json" {
		t.Errorf("seek content type = %q", response.Header().Get("Content-Type"))
	}
	var snapshot Snapshot
	if err := json.Unmarshal(response.Body.Bytes(), &snapshot); err != nil {
		t.Fatalf("decode seek response: %v", err)
	}
	if snapshot.SessionTimeMS != 3210 || snapshot.DurationMS != 5000 {
		t.Errorf("seek snapshot = %+v", snapshot)
	}
}

func TestWebHandlerSeekErrors(t *testing.T) {
	handler := WebHandler(t.TempDir(), NewState("test", nil), func(context.Context) error { return nil }, func(context.Context, int64) (Snapshot, error) {
		return Snapshot{}, errors.New("replay not started")
	})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/seek", strings.NewReader(`{"session_time_ms":0}`)))
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "replay not started") {
		t.Errorf("seek error response = %d %q", response.Code, response.Body.String())
	}
}

func TestWebHandlerSnapshotEndpoint(t *testing.T) {
	state := NewState("session-1", []Driver{{Number: 1, Acronym: "AAA"}})
	state.Apply(Event{SessionTimeMS: 123, Kind: "position", Position: &Position{DriverNumber: 1, Position: 1}})
	handler := WebHandler(t.TempDir(), state, nil, nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/snapshot", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("snapshot status = %d", response.Code)
	}
	var snapshot Snapshot
	if err := json.Unmarshal(response.Body.Bytes(), &snapshot); err != nil {
		t.Fatalf("decode snapshot response: %v", err)
	}
	if snapshot.SessionKey != "session-1" || snapshot.SessionTimeMS != 123 || len(snapshot.Drivers) != 1 {
		t.Errorf("snapshot response = %+v", snapshot)
	}
}

func TestWriteTextFrameLengthEncodings(t *testing.T) {
	tests := []struct {
		name       string
		length     int
		marker     byte
		headerSize int
	}{
		{name: "short", length: 125, marker: 125, headerSize: 2},
		{name: "16 bit", length: 126, marker: 126, headerSize: 4},
		{name: "16 bit max", length: 65535, marker: 126, headerSize: 4},
		{name: "64 bit", length: 65536, marker: 127, headerSize: 10},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			payload := bytes.Repeat([]byte("x"), test.length)
			var frame bytes.Buffer
			if err := writeTextFrame(&frame, payload); err != nil {
				t.Fatalf("writeTextFrame() error = %v", err)
			}
			data := frame.Bytes()
			if len(data) != test.headerSize+test.length || data[0] != 0x81 || data[1] != test.marker {
				t.Fatalf("frame header/length invalid: header=%v total=%d", data[:test.headerSize], len(data))
			}
			switch test.marker {
			case 126:
				if got := int(binary.BigEndian.Uint16(data[2:4])); got != test.length {
					t.Errorf("16-bit payload length = %d, want %d", got, test.length)
				}
			case 127:
				if got := binary.BigEndian.Uint64(data[2:10]); got != uint64(test.length) {
					t.Errorf("64-bit payload length = %d, want %d", got, test.length)
				}
			}
			if !bytes.Equal(data[test.headerSize:], payload) {
				t.Error("frame payload differs from input")
			}
		})
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestWriteTextFramePropagatesWriterError(t *testing.T) {
	if err := writeTextFrame(failingWriter{}, []byte("test")); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("writeTextFrame() error = %v, want closed pipe", err)
	}
}
