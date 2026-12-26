// Package analytics computes a one-step forecast without looking at the target.
package analytics

import (
	"math"
	"strconv"
)

const N = 50

type Result struct {
	Previous int      `json:"previous"`
	Forecast float64  `json:"forecast_rps"`
	Mean     float64  `json:"rolling_rps"`
	Sigma    float64  `json:"sigma"`
	Z        *float64 `json:"z_score"`
	Anomaly  bool     `json:"anomaly"`
	Ready    bool     `json:"ready"`
}

// Evaluate receives up to 51 samples, oldest first. Use Welford's
// recurrence to retain precision for streams with a large offset.
func Evaluate(samples []float64) Result {
	if len(samples) > N+1 {
		samples = samples[len(samples)-N-1:]
	}
	if len(samples) == 0 {
		return Result{}
	}
	n := len(samples) - 1
	r := Result{Previous: n, Ready: n == N}
	var m2 float64
	for i, x := range samples[:n] {
		d := x - r.Forecast
		r.Forecast += d / float64(i+1)
		m2 += d * (x - r.Forecast)
	}
	x := samples[n]
	r.Mean = r.Forecast + (x-r.Forecast)/float64(n+1)
	if !r.Ready {
		return r
	}
	r.Mean = r.Forecast + (x-samples[0])/N
	r.Sigma = math.Sqrt(math.Max(0, m2/N))
	if r.Sigma == 0 {
		r.Anomaly = x != r.Forecast
	} else {
		z := (x - r.Forecast) / r.Sigma
		r.Z = &z
		r.Anomaly = math.Abs(z) > 2
	}
	return r
}

func Parse(rows []string) (Result, error) {
	var values [N + 1]float64
	for i, row := range rows {
		v, err := strconv.ParseFloat(row, 64)
		if err != nil {
			return Result{}, err
		}
		values[i] = v
	}
	return Evaluate(values[:len(rows)]), nil
}
