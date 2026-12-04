package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type tvEndpointResult struct {
	Status      int    `json:"httpStatus,omitempty"`
	ResponseMs  int64  `json:"responseMs,omitempty"`
	State       string `json:"state"`
	Playability string `json:"playability,omitempty"`
}

var watchResponseAssignment = regexp.MustCompile(`\bytInitialPlayerResponse\s*=\s*`)

func probeTVNetwork(ctx context.Context, client *http.Client) summary {
	targets := []struct{ name, url string }{
		{"connectivity-http", "http://connectivitycheck.gstatic.com/generate_204"},
		{"connectivity-https", "https://www.google.com/generate_204"},
		{"youtube-api", "https://youtubei.googleapis.com/"},
		{"youtube-watch", "https://www.youtube.com/watch?v=jNQXAC9IVRw"},
		{"video-cdn", "https://redirector.googlevideo.com/"},
		{"kick-home", "https://kick.com/"},
	}
	type result struct {
		name string
		tvEndpointResult
	}
	results := make(chan result, len(targets))
	for _, target := range targets {
		go func() {
			results <- result{target.name, checkTVEndpoint(ctx, client, target.url, target.name == "youtube-watch")}
		}()
	}
	report := summary{State: "xray-tv-network-checked", TVNetwork: make(map[string]tvEndpointResult, len(targets))}
	for range targets {
		item := <-results
		report.TVNetwork[item.name] = item.tvEndpointResult
	}
	return report
}

func checkTVEndpoint(ctx context.Context, client *http.Client, address string, watch bool) tvEndpointResult {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return tvEndpointResult{State: "failed"}
	}
	if watch {
		request.Header.Set("Accept-Language", "en-US,en;q=0.9")
	}
	start := time.Now()
	response, err := client.Do(request)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return tvEndpointResult{State: "timeout"}
		}
		return tvEndpointResult{State: "failed"}
	}
	defer response.Body.Close()
	item := tvEndpointResult{State: "response", Status: response.StatusCode, ResponseMs: time.Since(start).Milliseconds()}
	if watch && response.StatusCode == http.StatusOK {
		item.Playability = publicWatchStatus(response.Body)
	}
	return item
}

func publicWatchStatus(reader io.Reader) string {
	data, err := io.ReadAll(io.LimitReader(reader, 2<<20))
	if err != nil {
		return "unknown"
	}
	marker := watchResponseAssignment.FindIndex(data)
	if marker == nil {
		return "unknown"
	}
	var response struct {
		PlayabilityStatus struct{ Status, Reason string }
	}
	if json.NewDecoder(bytes.NewReader(data[marker[1]:])).Decode(&response) != nil {
		return "unknown"
	}
	switch response.PlayabilityStatus.Status {
	case "OK":
		return "playable"
	case "LOGIN_REQUIRED", "AGE_CHECK_REQUIRED", "CONTENT_CHECK_REQUIRED":
		if strings.Contains(strings.ToLower(response.PlayabilityStatus.Reason), "not a bot") {
			return "bot-check"
		}
		return "sign-in-required"
	case "UNPLAYABLE", "ERROR", "LIVE_STREAM_OFFLINE":
		return "unavailable"
	default:
		return "unknown"
	}
}
