package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"f1-data/internal/timing"
)

const apiBase = "https://api.openf1.org/v1"

var errNoResults = errors.New("OpenF1 returned no results")

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "cache":
		cacheCommand(os.Args[2:])
	case "sessions":
		sessionsCommand(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
}
func usage() {
	fmt.Println("Usage: f1data <sessions|cache> [options]\n  sessions -year 2025\n  cache -session 9999 [-out data/session-9999.json]")
}

func cacheCommand(args []string) {
	fs := flag.NewFlagSet("cache", flag.ExitOnError)
	session := fs.String("session", "", "OpenF1 session_key (or latest)")
	out := fs.String("out", "", "cache file")
	fs.Parse(args)
	if *session == "" {
		log.Fatal("-session is required")
	}
	if *out == "" {
		*out = filepath.Join("data", "session-"+*session+".json")
	}
	ctx := context.Background()
	sessions, err := getJSON(ctx, "sessions", url.Values{"session_key": {*session}})
	if errors.Is(err, errNoResults) || (err == nil && len(sessions) == 0) {
		log.Fatalf("session_key %q was not found; run `go run ./cmd/f1data sessions -year <year>` to find a valid session key", *session)
	}
	if err != nil {
		log.Fatalf("fetch session metadata: %v", err)
	}
	metadata := sessions[0]
	meetingKey := textValue(metadata["meeting_key"])
	c := timing.Cache{
		SessionKey:  textValue(metadata["session_key"]),
		FetchedAt:   time.Now().UTC(),
		Year:        intValue(metadata["year"]),
		SessionName: textValue(metadata["session_name"]),
		MeetingKey:  meetingKey,
		Location:    textValue(metadata["location"]),
		CountryName: textValue(metadata["country_name"]),
		CircuitName: textValue(metadata["circuit_short_name"]),
	}
	if c.SessionKey == "" {
		c.SessionKey = *session
	}
	if meetingKey != "" {
		meetings, meetingErr := getJSON(ctx, "meetings", url.Values{"meeting_key": {meetingKey}})
		if meetingErr != nil && !errors.Is(meetingErr, errNoResults) {
			log.Printf("meeting metadata unavailable: %v", meetingErr)
		}
		if len(meetings) > 0 {
			c.MeetingName = textValue(meetings[0]["meeting_name"])
			c.OfficialName = textValue(meetings[0]["meeting_official_name"])
			if c.Location == "" {
				c.Location = textValue(meetings[0]["location"])
			}
			if c.CountryName == "" {
				c.CountryName = textValue(meetings[0]["country_name"])
			}
			if c.CircuitName == "" {
				c.CircuitName = textValue(meetings[0]["circuit_short_name"])
			}
		}
	}
	raw := map[string][]map[string]any{}
	for _, endpoint := range []string{"position", "intervals", "laps", "pit", "race_control", "drivers", "session_result", "stints", "weather"} {
		rows, err := getJSON(ctx, endpoint, url.Values{"session_key": {*session}})
		if err != nil {
			if errors.Is(err, errNoResults) {
				log.Printf("%s: no records for this session", endpoint)
				raw[endpoint] = nil
				continue
			}
			log.Fatalf("fetch %s: %v", endpoint, err)
		}
		raw[endpoint] = rows
		log.Printf("%s: %d records", endpoint, len(rows))
	}
	c.Drivers = drivers(raw["drivers"])
	c.Stints = stints(raw["stints"])
	log.Printf("session: %s — %s, %s", c.MeetingName, c.Location, c.SessionName)
	if err := timing.Normalize(&c, raw); err != nil {
		log.Fatal(err)
	}
	for _, r := range raw["session_result"] {
		c.Results = append(c.Results, timing.Result{DriverNumber: intValue(r["driver_number"]), Position: intValue(r["position"])})
	}
	if err := os.MkdirAll(filepath.Dir(*out), 0755); err != nil {
		log.Fatal(err)
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		log.Fatal(err)
	}
	if err = os.WriteFile(*out, b, 0644); err != nil {
		log.Fatal(err)
	}
	log.Printf("saved %d normalized events to %s", len(c.Events), *out)
}
func sessionsCommand(args []string) {
	fs := flag.NewFlagSet("sessions", flag.ExitOnError)
	year := fs.String("year", "", "season year")
	fs.Parse(args)
	q := url.Values{}
	if *year != "" {
		q.Set("year", *year)
	}
	rows, err := getJSON(context.Background(), "sessions", q)
	if err != nil {
		log.Fatal(err)
	}
	b, _ := json.MarshalIndent(rows, "", "  ")
	fmt.Println(string(b))
}
func getJSON(ctx context.Context, endpoint string, q url.Values) ([]map[string]any, error) {
	u := apiBase + "/" + endpoint
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		if resp.StatusCode == http.StatusNotFound && strings.Contains(string(body), "No results found") {
			return nil, errNoResults
		}
		return nil, fmt.Errorf("OpenF1 %s: %s: %s", endpoint, resp.Status, strings.TrimSpace(string(body)))
	}
	var rows []map[string]any
	if err = json.NewDecoder(resp.Body).Decode(&rows); err != nil {
		return nil, err
	}
	return rows, nil
}
func drivers(rows []map[string]any) []timing.Driver {
	out := make([]timing.Driver, 0, len(rows))
	seen := map[int]bool{}
	for _, r := range rows {
		n := intValue(r["driver_number"])
		if seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, timing.Driver{Number: n, Acronym: fmt.Sprint(r["name_acronym"]), Team: fmt.Sprint(r["team_name"]), Color: strings.TrimPrefix(fmt.Sprint(r["team_colour"]), "#")})
	}
	return out
}
func intValue(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return 0
}
func textValue(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}
func stints(rows []map[string]any) []timing.Stint {
	out := make([]timing.Stint, 0, len(rows))
	for _, row := range rows {
		out = append(out, timing.Stint{DriverNumber: intValue(row["driver_number"]), StintNumber: intValue(row["stint_number"]), LapStart: intValue(row["lap_start"]), LapEnd: intValue(row["lap_end"]), Compound: textValue(row["compound"]), TyreAgeAtStart: intValue(row["tyre_age_at_start"])})
	}
	return out
}
