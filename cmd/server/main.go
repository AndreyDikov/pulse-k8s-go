package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	_ "net/http/pprof"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/redis/go-redis/v9"
	"pulse/internal/analytics"
)

var (
	accepted  = promauto.NewCounter(prometheus.CounterOpts{Name: "pulse_events_total", Help: "Events processed successfully."})
	spikes    = promauto.NewCounter(prometheus.CounterOpts{Name: "pulse_anomalies_total", Help: "Anomalous RPS observations."})
	cacheHits = promauto.NewCounter(prometheus.CounterOpts{Name: "pulse_cache_hits_total", Help: "Analysis snapshots returned from Redis."})
	failures  = promauto.NewCounter(prometheus.CounterOpts{Name: "pulse_failures_total", Help: "Rejected or failed ingestion attempts."})
	latency   = promauto.NewHistogram(prometheus.HistogramOpts{Name: "pulse_ingest_seconds", Help: "POST /analyze duration.", Buckets: []float64{.0005, .001, .002, .005, .01, .025, .05, .1, .25, .5, 1, 2}})
	// One atomic operation orders the stream across all pods and invalidates the read cache.
	appendSample = redis.NewScript(`
 redis.call("RPUSH",KEYS[1],ARGV[1])
 redis.call("LTRIM",KEYS[1],-51,-1)
 redis.call("DEL",KEYS[2])
 redis.call("SET",KEYS[3],ARGV[2])
 return redis.call("LRANGE",KEYS[1],0,-1)`)
)

const history = "pulse:window"
const snapshot = "pulse:cache"
const latest = "pulse:latest"

type Event struct {
	Timestamp time.Time `json:"timestamp"`
	CPU       *float64  `json:"cpu"`
	RPS       *float64  `json:"rps"`
}
type Answer struct {
	Event Event `json:"event"`
	analytics.Result
}
type response struct {
	body []byte
	err  error
}
type task struct {
	ctx   context.Context
	event Event
	reply chan response
}
type server struct {
	db    *redis.Client
	queue chan task
}

func decode(reader io.Reader) (Event, error) {
	var e Event
	d := json.NewDecoder(reader)
	d.DisallowUnknownFields()
	if err := d.Decode(&e); err != nil {
		return e, err
	}
	if d.Decode(&struct{}{}) != io.EOF || e.Timestamp.IsZero() || e.CPU == nil || e.RPS == nil || *e.CPU < 0 || *e.CPU > 100 || *e.RPS < 0 || *e.RPS > 1e12 {
		return e, errors.New("invalid metric")
	}
	return e, nil
}

func calculate(rows []string, e Event) ([]byte, error) {
	result, err := analytics.Parse(rows)
	if err != nil {
		return nil, err
	}
	return json.Marshal(Answer{e, result})
}

func (s *server) worker() {
	for job := range s.queue {
		if job.ctx.Err() != nil {
			job.reply <- response{nil, job.ctx.Err()}
			continue
		}
		raw, _ := json.Marshal(job.event)
		x := strconv.FormatFloat(*job.event.RPS, 'g', -1, 64)
		rows, err := appendSample.Run(job.ctx, s.db, []string{history, snapshot, latest}, x, raw).StringSlice()
		if err != nil {
			job.reply <- response{nil, err}
			continue
		}
		res, err := analytics.Parse(rows)
		if err != nil {
			job.reply <- response{nil, err}
			continue
		}
		body, err := json.Marshal(Answer{job.event, res})
		if err == nil {
			accepted.Inc()
			if res.Anomaly {
				spikes.Inc()
			}
		}
		job.reply <- response{body, err}
	}
}

func send(w http.ResponseWriter, b []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.Write(b)
}

func (s *server) post(w http.ResponseWriter, r *http.Request) {
	timer := prometheus.NewTimer(latency)
	defer timer.ObserveDuration()
	e, err := decode(http.MaxBytesReader(w, r.Body, 2048))
	if err != nil {
		failures.Inc()
		http.Error(w, "expected timestamp (RFC3339), cpu (0..100), rps (0..1e12)", 400)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	job := task{ctx, e, make(chan response, 1)}
	select {
	case s.queue <- job:
	default:
		failures.Inc()
		http.Error(w, "queue full", 503)
		return
	}
	select {
	case out := <-job.reply:
		if out.err != nil {
			failures.Inc()
			http.Error(w, "storage unavailable", 503)
			return
		}
		send(w, out.body)
	case <-ctx.Done():
		failures.Inc()
		http.Error(w, "deadline exceeded", 504)
	}
}

// WATCH prevents a concurrent writer from repopulating the cache with stale data.
func (s *server) get(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	cache := r.URL.Query().Get("cache") != "off"
	if cache {
		if b, err := s.db.Get(ctx, snapshot).Bytes(); err == nil {
			cacheHits.Inc()
			w.Header().Set("X-Cache", "HIT")
			send(w, b)
			return
		}
	}
	var body []byte
	err := s.db.Watch(ctx, func(tx *redis.Tx) error {
		p := tx.Pipeline()
		list := p.LRange(ctx, history, 0, -1)
		last := p.Get(ctx, latest)
		if _, err := p.Exec(ctx); err != nil {
			return err
		}
		var e Event
		if err := json.Unmarshal([]byte(last.Val()), &e); err != nil {
			return err
		}
		var err error
		body, err = calculate(list.Val(), e)
		if err != nil {
			return err
		}
		_, err = tx.TxPipelined(ctx, func(p redis.Pipeliner) error {
			if cache {
				p.Set(ctx, snapshot, body, 30*time.Second)
			} else {
				p.Ping(ctx)
			}
			return nil
		})
		return err
	}, history, latest)
	if errors.Is(err, redis.TxFailedErr) {
		// A concurrent update invalidated the optimistic read. Fetch one consistent snapshot.
		p := s.db.TxPipeline()
		rows := p.LRange(ctx, history, 0, -1)
		last := p.Get(ctx, latest)
		_, err = p.Exec(ctx)
		if err == nil {
			var e Event
			err = json.Unmarshal([]byte(last.Val()), &e)
			if err == nil {
				body, err = calculate(rows.Val(), e)
			}
		}
	}
	if errors.Is(err, redis.Nil) {
		http.Error(w, "empty stream", 404)
		return
	}
	if err != nil {
		http.Error(w, "storage unavailable", 503)
		return
	}
	send(w, body)
}

func main() {
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = "localhost:6379"
	}
	db := redis.NewClient(&redis.Options{Addr: addr, MaxRetries: -1, DialTimeout: time.Second, ReadTimeout: time.Second, WriteTimeout: time.Second, ContextTimeoutEnabled: true})
	defer db.Close()
	s := &server{db, make(chan task, 256)}
	for range 16 {
		go s.worker()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /analyze", s.post)
	mux.HandleFunc("GET /analyze", s.get)
	mux.Handle("GET /metrics", promhttp.Handler())
	mux.HandleFunc("GET /live", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, r *http.Request) {
		if db.Ping(r.Context()).Err() != nil {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(204)
	})
	go func() { log.Print(http.ListenAndServe("127.0.0.1:6060", nil)) }()
	httpServer := http.Server{Addr: ":8080", Handler: mux, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	go func() {
		log.Print("pulse listening on :8080")
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()
	<-ctx.Done()
	timeout, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	httpServer.Shutdown(timeout)
}
