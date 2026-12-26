// Open-loop generator. One deadline per request, with a bounded in-flight count.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"sync"
	"time"
)

type sample struct {
	ms             float64
	ok, spike, hit bool
}

func main() {
	url := flag.String("url", "http://pulse:8080/analyze", "full URL")
	rate := flag.Int("rate", 500, "scheduled requests per second")
	seconds := flag.Int("seconds", 300, "run length")
	get := flag.Bool("get", false, "read instead of ingest")
	host := flag.String("host", "", "optional ingress host")
	flag.Parse()
	if *rate <= 0 || *seconds <= 0 {
		os.Exit(2)
	}
	client := http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 128, IdleConnTimeout: 10 * time.Second}, Timeout: 3 * time.Second}
	n := *rate * *seconds
	samples := make([]sample, n)
	sem := make(chan struct{}, 128)
	var wg sync.WaitGroup
	start := time.Now()
	fmt.Printf("start=%s url=%s host=%s get=%v target=%d seconds=%d\n", start.UTC().Format(time.RFC3339Nano), *url, *host, *get, *rate, *seconds)
	for i := range n {
		time.Sleep(time.Until(start.Add(time.Duration(i) * time.Second / time.Duration(*rate))))
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			x := 490 + i%21
			if i%200 == 0 {
				x = 900
			}
			payload := fmt.Sprintf(`{"timestamp":"%s","cpu":%d,"rps":%d}`, time.Now().UTC().Format(time.RFC3339Nano), 40+i%20, x)
			req, _ := http.NewRequest("POST", *url, bytes.NewBufferString(payload))
			if *get {
				req, _ = http.NewRequest("GET", *url, nil)
			}
			if *host != "" {
				req.Host = *host
			}
			req.Header.Set("Content-Type", "application/json")
			t := time.Now()
			res, err := client.Do(req)
			var a struct {
				Anomaly bool     `json:"anomaly"`
				Mean    *float64 `json:"rolling_rps"`
			}
			var ok, hit bool
			if err == nil {
				body, e := io.ReadAll(res.Body)
				res.Body.Close()
				ok = e == nil && res.StatusCode == 200 && json.Unmarshal(body, &a) == nil && a.Mean != nil
				hit = res.Header.Get("X-Cache") == "HIT"
			}
			samples[i] = sample{float64(time.Since(t).Microseconds()) / 1000, ok, a.Anomaly, hit}
		}()
	}
	wg.Wait()
	elapsed := time.Since(start).Seconds()
	for i := 0; i < n; i += 10 * *rate {
		end := min(i+10**rate, n)
		report(i / *rate, samples[i:end], float64(end-i)/float64(*rate))
	}
	if report(-1, samples, elapsed) > 0 {
		os.Exit(1)
	}
}
func report(offset int, items []sample, elapsed float64) int {
	var times []float64
	var total float64
	var failed, spikes, hits int
	for _, s := range items {
		if !s.ok {
			failed++
		}
		if s.spike {
			spikes++
		}
		if s.hit {
			hits++
		}
		total += s.ms
		times = append(times, s.ms)
	}
	sort.Float64s(times)
	n := len(items)
	fmt.Printf("offset=%d elapsed=%.3f n=%d failed=%d good_rps=%.2f avg_ms=%.3f p50_ms=%.3f p95_ms=%.3f p99_ms=%.3f max_ms=%.3f anomalies=%d hits=%d\n", offset, elapsed, n, failed, float64(n-failed)/elapsed, total/float64(n), times[(n-1)/2], times[(n-1)*95/100], times[(n-1)*99/100], times[n-1], spikes, hits)
	return failed
}
