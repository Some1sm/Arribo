package main

// GTFS Realtime CLI dump command (arribo gtfsrt-dump).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

var gtfsRtCLIBackoffCfg = upstreamBackoffConfig{
	Base: 1 * time.Second,
	Min:  500 * time.Millisecond,
	Max:  15 * time.Second,
}

func readInputBytes(target string) ([]byte, error) {
	const maxBody = 32 * 1024 * 1024
	var rc io.ReadCloser
	if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
		backoffKey := "gtfsrt_cli:" + upstreamHostKey(target)
		cfg := gtfsRtCLIBackoffCfg
		const maxAttempts = 3
		for attempt := 1; attempt <= maxAttempts; attempt++ {
			if err := upstreamGuard.waitCooldown(context.Background(), backoffKey); err != nil {
				return nil, err
			}
			req, err := http.NewRequest(http.MethodGet, target, nil)
			if err != nil {
				return nil, err
			}
			req.Header.Set("User-Agent", "arribo-gtfsrt/1")
			resp, err := defaultHTTPClient.Do(req)
			if err != nil {
				return nil, err
			}
			if resp.StatusCode == http.StatusOK {
				upstreamGuard.recordSuccess(backoffKey)
				rc = resp.Body
				break
			}
			status := resp.StatusCode
			delay, retryable := upstreamGuard.recordResponse(backoffKey, resp, cfg)
			resp.Body.Close()
			if retryable && attempt < maxAttempts && sleepWithContext(context.Background(), delay) {
				continue
			}
			return nil, fmt.Errorf("HTTP status %d", status)
		}
	} else {
		f, err := os.Open(target)
		if err != nil {
			return nil, err
		}
		rc = f
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, maxBody+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxBody {
		return nil, errors.New("input exceeds 32 MiB limit")
	}
	return b, nil
}

// CLI handler: arribo gtfsrt-dump <file.pb | http(s)://url> [--json]
func runGtfsRtDump(args []string) int {
	usage := func() { fmt.Fprintln(os.Stderr, "Usage: arribo gtfsrt-dump <file.pb | http(s)://url> [--json]") }
	var target string
	var jsonOutput bool
	for _, arg := range args {
		if arg == "--json" {
			jsonOutput = true
		} else if strings.HasPrefix(arg, "-") || target != "" {
			usage()
			return 1
		} else {
			target = arg
		}
	}
	if target == "" {
		usage()
		return 1
	}

	b, err := readInputBytes(target)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fetch/read error:", err)
		return 2
	}
	msg, err := decodeGtfsRealtime(b)
	if err != nil {
		fmt.Fprintln(os.Stderr, "decode error:", err)
		return 2
	}
	if jsonOutput {
		out, err := json.Marshal(msg)
		if err != nil {
			fmt.Fprintln(os.Stderr, "json error:", err)
			return 2
		}
		fmt.Println(string(out))
		return 0
	}

	printSummary(msg)
	return 0
}

func printSummary(msg *FeedMessage) {
	fmt.Printf("GTFS-RT Version: %s\nTimestamp:       %d\nTotal Entities:  %d\n",
		msg.Header.GtfsRealtimeVersion, msg.Header.Timestamp, len(msg.Entities))
	var tu, vp, al []Entity
	for _, e := range msg.Entities {
		if e.TripUpdate != nil {
			tu = append(tu, e)
		}
		if e.Vehicle != nil {
			vp = append(vp, e)
		}
		if e.Alert != nil {
			al = append(al, e)
		}
	}
	fmt.Printf("Trip Updates:    %d\nVehicles:        %d\nAlerts:          %d\n", len(tu), len(vp), len(al))
	if len(tu) > 0 {
		fmt.Println("\nTrip Updates (first 3):")
		for _, e := range tu[:min(3, len(tu))] {
			del := "none"
			if e.TripUpdate.Delay != nil {
				del = fmt.Sprintf("%ds", *e.TripUpdate.Delay)
			}
			fmt.Printf("  [%s] TripID=%s RouteID=%s Delay=%s StopTimes=%d\n",
				e.ID, e.TripUpdate.Trip.TripID, e.TripUpdate.Trip.RouteID, del, len(e.TripUpdate.StopTimeUpdates))
		}
	}
	if len(vp) > 0 {
		fmt.Println("\nVehicles (first 3):")
		for _, e := range vp[:min(3, len(vp))] {
			var lat, lon float32
			if e.Vehicle.Position != nil {
				lat, lon = e.Vehicle.Position.Latitude, e.Vehicle.Position.Longitude
			}
			id, st := "", "unknown"
			if e.Vehicle.Vehicle != nil {
				id = e.Vehicle.Vehicle.ID
			}
			if e.Vehicle.CurrentStatus != nil {
				st = enumName(*e.Vehicle.CurrentStatus, vehicleStatusNames)
			}
			fmt.Printf("  [%s] VehicleID=%s Pos=(%.5f, %.5f) Status=%s StopID=%s\n",
				e.ID, id, lat, lon, st, e.Vehicle.StopID)
		}
	}
	if len(al) > 0 {
		fmt.Println("\nAlerts (first 3):")
		for _, e := range al[:min(3, len(al))] {
			hdr := ""
			if len(e.Alert.HeaderText) > 0 {
				hdr = e.Alert.HeaderText[0].Text
			}
			fmt.Printf("  [%s] Cause=%s Effect=%s Header=%q Entities=%d\n",
				e.ID, enumName(e.Alert.Cause, causeNames), enumName(e.Alert.Effect, effectNames), hdr, len(e.Alert.InformedEntities))
		}
	}
}
