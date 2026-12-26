package analytics

import (
	"math"
	"math/rand"
	"testing"
)

func TestBoundary(t *testing.T) {
	a := make([]float64, N+1)
	for i := range a {
		a[i] = 100 + float64(i%2)*2
	}
	if Evaluate(a[:N]).Ready {
		t.Fatal("warm up")
	}
	a[N] = 103
	r := Evaluate(a)
	if r.Anomaly || *r.Z != 2 || r.Forecast != 101 || r.Mean != 101.06 {
		t.Fatal(r)
	}
	a[N] = 98
	if !Evaluate(a).Anomaly {
		t.Fatal("negative spike")
	}
	for i := range a {
		a[i] = 3
	}
	if Evaluate(a).Anomaly {
		t.Fatal("constant")
	}
	a[N] = 7
	if !Evaluate(a).Anomaly {
		t.Fatal("zero variance")
	}
}

func TestSynthetic(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	var stream []float64
	var tp, fp, tn, fn, hit int
	var strictTP, strictFP int
	var ape float64
	const total = 10000
	for i := 0; i < N+total; i++ {
		spike := rng.Float64() < 0.02
		x := 500 + 20*math.Sin(float64(i)/90) + rng.NormFloat64()*18
		if spike {
			x += 180
		}
		stream = append(stream, x)
		r := Evaluate(stream)
		if !r.Ready {
			continue
		}
		e := math.Abs(x-r.Forecast) / x
		// Compare a stricter threshold on exactly the same observations.
		if r.Z != nil && math.Abs(*r.Z) > 3 {
			if spike {
				strictTP++
			} else {
				strictFP++
			}
		}
		ape += e
		if e <= 0.10 {
			hit++
		}
		switch {
		case spike && r.Anomaly:
			tp++
		case spike:
			fn++
		case r.Anomaly:
			fp++
		default:
			tn++
		}
	}
	fpr := 100 * float64(fp) / float64(fp+tn)
	t.Logf("comparison only: |z|>3 TP=%d FP=%d FN=%d precision=%.3f%% recall=%.3f%%", strictTP, strictFP, tp+fn-strictTP, 100*float64(strictTP)/float64(strictTP+strictFP), 100*float64(strictTP)/float64(tp+fn))
	t.Logf("seed=42 n=%d TP=%d FP=%d TN=%d FN=%d FPR=%.3f%% precision=%.3f%% recall=%.3f%% accuracy=%.3f%% hit10=%.3f%% MAPE=%.3f%%", total, tp, fp, tn, fn, fpr, 100*float64(tp)/float64(tp+fp), 100*float64(tp)/float64(tp+fn), 100*float64(tp+tn)/total, 100*float64(hit)/total, 100*ape/total)
	if fpr >= 10 || hit <= 7000 || tp+tn <= 7000 || tp*10 <= 7*(tp+fn) {
		t.Fail()
	}
}
