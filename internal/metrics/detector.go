package metrics

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"logsentinel/internal/model"
)

type Evaluation struct {
	Triggered   bool                  `json:"triggered"`
	LatestValue *float64              `json:"latest_value,omitempty"`
	SeriesCount int                   `json:"series_count"`
	Snapshot    *model.MetricSnapshot `json:"snapshot,omitempty"`
}

// Evaluate inspects Prometheus time series according to the monitor's detector configuration.
func Evaluate(mon model.MetricMonitor, series []model.MetricSeries) Evaluation {
	if len(series) == 0 {
		return Evaluation{Triggered: false, SeriesCount: 0}
	}

	var latestVal *float64
	var bestSnap *model.MetricSnapshot
	bestScore := -1.0

	for _, s := range series {
		if len(s.Points) == 0 {
			continue
		}
		last := s.Points[len(s.Points)-1].Value
		if latestVal == nil || last > *latestVal {
			v := last
			latestVal = &v
		}

		var snap *model.MetricSnapshot
		var score float64
		switch mon.DetectorType {
		case model.DetectorThreshold:
			snap, score = evalThreshold(mon, s)
		case model.DetectorTrend:
			snap, score = evalTrend(mon, s)
		default:
			snap, score = evalSpike(mon, s)
		}
		if snap != nil && score > bestScore {
			bestScore = score
			bestSnap = snap
		}
	}

	if bestSnap != nil {
		bestSnap.MonitorID = mon.ID
		bestSnap.MonitorName = mon.Name
		bestSnap.DashboardUID = mon.DashboardUID
		bestSnap.PanelTitle = mon.Name
		bestSnap.PromQL = mon.PromQLQuery
		bestSnap.DetectorType = string(mon.DetectorType)
		return Evaluation{
			Triggered:   true,
			LatestValue: latestVal,
			SeriesCount: len(series),
			Snapshot:    bestSnap,
		}
	}

	// Even when no anomaly triggered, return a preview snapshot of the first series for UI visualization.
	first := series[0]
	preview := &model.MetricSnapshot{
		MonitorID:    mon.ID,
		MonitorName:  mon.Name,
		DashboardUID: mon.DashboardUID,
		PanelTitle:   mon.Name,
		PromQL:       mon.PromQLQuery,
		DetectorType: string(mon.DetectorType),
		BaselineAvg:  mean(first.Points),
		RecentAvg:    mean(tailPoints(first.Points, 3)),
		PeakValue:    first.Points[len(first.Points)-1].Value,
		PeakTime:     first.Points[len(first.Points)-1].Timestamp,
		SeriesLabels: first.Labels,
		Points:       downsample(first.Points, 60),
	}
	return Evaluation{
		Triggered:   false,
		LatestValue: latestVal,
		SeriesCount: len(series),
		Snapshot:    preview,
	}
}

func evalThreshold(mon model.MetricMonitor, s model.MetricSeries) (*model.MetricSnapshot, float64) {
	recent := tailPoints(s.Points, 4)
	if len(recent) == 0 {
		return nil, 0
	}
	minBreaches := 2
	if len(recent) < 2 {
		minBreaches = 1
	}

	if mon.ThresholdMax != nil {
		maxTh := *mon.ThresholdMax
		breaches := 0
		peak := recent[0]
		for _, p := range recent {
			if p.Value > maxTh {
				breaches++
				if p.Value > peak.Value {
					peak = p
				}
			}
		}
		if breaches >= minBreaches {
			return &model.MetricSnapshot{
				Reason:       fmt.Sprintf("Значение превысило порог %.4g (пик: %.4g, %d точек подряд)", maxTh, peak.Value, breaches),
				Direction:    "above",
				BaselineAvg:  mean(s.Points),
				RecentAvg:    mean(recent),
				PeakValue:    peak.Value,
				PeakTime:     peak.Timestamp,
				SeriesLabels: s.Labels,
				Points:       downsample(s.Points, 60),
			}, peak.Value - maxTh
		}
	}

	if mon.ThresholdMin != nil {
		minTh := *mon.ThresholdMin
		breaches := 0
		trough := recent[0]
		for _, p := range recent {
			if p.Value < minTh {
				breaches++
				if p.Value < trough.Value {
					trough = p
				}
			}
		}
		if breaches >= minBreaches {
			return &model.MetricSnapshot{
				Reason:       fmt.Sprintf("Значение упало ниже порога %.4g (минимум: %.4g, %d точек)", minTh, trough.Value, breaches),
				Direction:    "below",
				BaselineAvg:  mean(s.Points),
				RecentAvg:    mean(recent),
				PeakValue:    trough.Value,
				PeakTime:     trough.Timestamp,
				SeriesLabels: s.Labels,
				Points:       downsample(s.Points, 60),
			}, minTh - trough.Value
		}
	}

	return nil, 0
}

func evalSpike(mon model.MetricMonitor, s model.MetricSeries) (*model.MetricSnapshot, float64) {
	n := len(s.Points)
	if n < 8 {
		return nil, 0
	}
	split := int(float64(n) * 0.75)
	if split < 5 {
		split = n - 3
	}
	basePts := s.Points[:split]
	recentPts := s.Points[split:]

	baseMean := mean(basePts)
	baseStd := stddev(basePts, baseMean)
	recentMean := mean(recentPts)

	// Floor stddev to avoid divide-by-zero on very flat baselines
	effStd := baseStd
	minFloor := math.Abs(baseMean) * 0.05
	if minFloor < 1e-6 {
		minFloor = 1e-6
	}
	if effStd < minFloor {
		effStd = minFloor
	}

	sensitivity := mon.Sensitivity
	if sensitivity <= 0 {
		sensitivity = 3.0
	}

	// Find most extreme point in recent window
	extreme := recentPts[0]
	bestAbsZ := 0.0
	signedZ := 0.0
	for _, p := range recentPts {
		z := (p.Value - baseMean) / effStd
		if math.Abs(z) > bestAbsZ {
			bestAbsZ = math.Abs(z)
			signedZ = z
			extreme = p
		}
	}

	direction := "above"
	if signedZ < 0 {
		direction = "below"
	}

	wantDir := mon.Direction
	if wantDir == "" {
		wantDir = "both"
	}
	if wantDir != "both" && wantDir != direction {
		return nil, 0
	}

	// Require at least 25% relative deviation from baseline (or non-trivial absolute change if baseline ~ 0)
	relChange := 0.0
	if math.Abs(baseMean) > 1e-6 {
		relChange = math.Abs(extreme.Value-baseMean) / math.Abs(baseMean)
	} else if math.Abs(extreme.Value) > 1e-3 {
		relChange = 1.0
	}

	if bestAbsZ >= sensitivity && relChange >= 0.25 {
		dirWord := "Резкий всплеск"
		if direction == "below" {
			dirWord = "Резкое падение"
		}
		return &model.MetricSnapshot{
			Reason: fmt.Sprintf("%s метрики: baseline %.4g → пик %.4g (отклонение %.1fσ, %+.0f%%)",
				dirWord, baseMean, extreme.Value, signedZ, ((extreme.Value-baseMean)/math.Max(math.Abs(baseMean), 1e-6))*100),
			Direction:    direction,
			BaselineAvg:  baseMean,
			RecentAvg:    recentMean,
			PeakValue:    extreme.Value,
			PeakTime:     extreme.Timestamp,
			ZScore:       signedZ,
			SeriesLabels: s.Labels,
			Points:       downsample(s.Points, 60),
		}, bestAbsZ
	}
	return nil, 0
}

func evalTrend(mon model.MetricMonitor, s model.MetricSeries) (*model.MetricSnapshot, float64) {
	n := len(s.Points)
	if n < 10 {
		return nil, 0
	}

	// Simple linear regression over index x = 0..n-1
	var sumX, sumY, sumXY, sumXX float64
	for i, p := range s.Points {
		x := float64(i)
		y := p.Value
		sumX += x
		sumY += y
		sumXY += x * y
		sumXX += x * x
	}
	nf := float64(n)
	denom := nf*sumXX - sumX*sumX
	if denom == 0 {
		return nil, 0
	}
	slope := (nf*sumXY - sumX*sumY) / denom
	intercept := (sumY - slope*sumX) / nf

	// R-squared goodness of fit
	meanY := sumY / nf
	var ssTot, ssRes float64
	for i, p := range s.Points {
		pred := intercept + slope*float64(i)
		ssRes += (p.Value - pred) * (p.Value - pred)
		ssTot += (p.Value - meanY) * (p.Value - meanY)
	}
	if ssTot <= 1e-9 {
		return nil, 0
	}
	r2 := 1.0 - (ssRes / ssTot)

	startAvg := mean(s.Points[:max(3, n/5)])
	endAvg := mean(s.Points[n-max(3, n/5):])
	if math.Abs(startAvg) < 1e-6 {
		return nil, 0
	}
	growthPct := ((endAvg - startAvg) / math.Abs(startAvg)) * 100.0

	// Use Sensitivity as R²/growth guard: default 3.0 -> min growth 30%, R² >= 0.7
	minGrowth := 30.0
	if mon.Sensitivity > 0 {
		minGrowth = mon.Sensitivity * 10.0
	}

	if slope > 0 && r2 >= 0.7 && growthPct >= minGrowth {
		last := s.Points[n-1]
		return &model.MetricSnapshot{
			Reason: fmt.Sprintf("Устойчивый монотонный рост (возможная утечка): %.4g → %.4g (+%.1f%%, R²=%.2f)",
				startAvg, endAvg, growthPct, r2),
			Direction:    "above",
			BaselineAvg:  startAvg,
			RecentAvg:    endAvg,
			PeakValue:    last.Value,
			PeakTime:     last.Timestamp,
			GrowthPct:    growthPct,
			SeriesLabels: s.Labels,
			Points:       downsample(s.Points, 60),
		}, growthPct * r2
	}
	return nil, 0
}

func FormatSeriesLabels(labels map[string]string) string {
	if len(labels) == 0 {
		return ""
	}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%s", k, labels[k]))
	}
	return strings.Join(parts, ", ")
}

func mean(pts []model.MetricPoint) float64 {
	if len(pts) == 0 {
		return 0
	}
	sum := 0.0
	for _, p := range pts {
		sum += p.Value
	}
	return sum / float64(len(pts))
}

func stddev(pts []model.MetricPoint, avg float64) float64 {
	if len(pts) < 2 {
		return 0
	}
	sum := 0.0
	for _, p := range pts {
		d := p.Value - avg
		sum += d * d
	}
	return math.Sqrt(sum / float64(len(pts)))
}

func tailPoints(pts []model.MetricPoint, count int) []model.MetricPoint {
	if len(pts) <= count {
		return pts
	}
	return pts[len(pts)-count:]
}

func downsample(pts []model.MetricPoint, maxPoints int) []model.MetricPoint {
	if len(pts) <= maxPoints || maxPoints <= 2 {
		out := make([]model.MetricPoint, len(pts))
		copy(out, pts)
		return out
	}
	out := make([]model.MetricPoint, 0, maxPoints)
	step := float64(len(pts)-1) / float64(maxPoints-1)
	for i := 0; i < maxPoints; i++ {
		idx := int(math.Round(float64(i) * step))
		if idx >= len(pts) {
			idx = len(pts) - 1
		}
		out = append(out, pts[idx])
	}
	return out
}
