package metrics

import (
	"testing"
	"time"

	"logsentinel/internal/model"
)

func makePoints(vals []float64) []model.MetricPoint {
	start := time.Now().UTC().Add(-time.Duration(len(vals)) * time.Minute)
	pts := make([]model.MetricPoint, len(vals))
	for i, v := range vals {
		pts[i] = model.MetricPoint{
			Timestamp: start.Add(time.Duration(i) * time.Minute),
			Value:     v,
		}
	}
	return pts
}

func TestSpikeDetectorTriggersOnJump(t *testing.T) {
	mon := model.MetricMonitor{
		Name:         "Latency p95",
		DetectorType: model.DetectorSpike,
		Sensitivity:  3.0,
		Direction:    "above",
	}
	pts := makePoints([]float64{100, 102, 98, 101, 99, 103, 97, 100, 101, 99, 102, 420, 480, 510})
	ev := Evaluate(mon, []model.MetricSeries{{Labels: map[string]string{"app": "orders"}, Points: pts}})
	if !ev.Triggered || ev.Snapshot == nil {
		t.Fatalf("expected spike anomaly to trigger, got %+v", ev)
	}
	if ev.Snapshot.Direction != "above" || ev.Snapshot.PeakValue != 510 {
		t.Fatalf("unexpected spike snapshot: %+v", ev.Snapshot)
	}
}

func TestTrendDetectorCatchesMemoryLeak(t *testing.T) {
	mon := model.MetricMonitor{
		Name:         "Memory RSS",
		DetectorType: model.DetectorTrend,
		Sensitivity:  3.0,
	}
	pts := makePoints([]float64{100, 110, 120, 130, 140, 150, 160, 170, 180, 190, 200, 210})
	ev := Evaluate(mon, []model.MetricSeries{{Labels: map[string]string{"pod": "api-1"}, Points: pts}})
	if !ev.Triggered || ev.Snapshot == nil {
		t.Fatalf("expected trend anomaly to trigger, got %+v", ev)
	}
	if ev.Snapshot.GrowthPct < 50 {
		t.Fatalf("expected strong growth pct, got %.1f", ev.Snapshot.GrowthPct)
	}
}

func TestThresholdDetector(t *testing.T) {
	maxVal := 5.0
	mon := model.MetricMonitor{
		Name:         "5xx Rate",
		DetectorType: model.DetectorThreshold,
		ThresholdMax: &maxVal,
	}
	pts := makePoints([]float64{0.1, 0.2, 0.1, 0.3, 8.5, 9.2})
	ev := Evaluate(mon, []model.MetricSeries{{Points: pts}})
	if !ev.Triggered {
		t.Fatalf("expected threshold anomaly to trigger")
	}
}
