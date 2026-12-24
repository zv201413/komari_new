package metric

import (
	"context"
	"testing"
	"time"
)

func TestPingLatencyAggregationsExcludeFailedSamples(t *testing.T) {
	ctx := context.Background()
	s := newRollupStore(t, RollupPolicy{Tiers: []RollupTier{{Interval: time.Minute, Retention: 24 * time.Hour}}})
	if err := s.CreateMetric(ctx, Definition{Name: "ping.latency_ms", Type: TypeGauge, RetentionDays: 30}); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	points := []Point{{MetricName: "ping.latency_ms", EntityID: "node", Timestamp: base.Add(time.Second), Value: 100}, {MetricName: "ping.latency_ms", EntityID: "node", Timestamp: base.Add(2 * time.Second), Value: -1}}
	if err := s.WriteBatch(ctx, points); err != nil {
		t.Fatal(err)
	}
	query := AggregateQuery{Query: Query{MetricName: "ping.latency_ms", EntityID: "node", Start: base, End: base.Add(time.Minute)}, Aggregation: AggAvg, Interval: time.Minute}
	assert := func(rows []AggregatePoint, err error) {
		t.Helper()
		if err != nil || len(rows) != 1 || rows[0].Value != 100 || rows[0].Count != 1 {
			t.Fatalf("aggregation contains failures: %+v %v", rows, err)
		}
	}
	assert(s.Aggregate(ctx, query))
	assert(AggregatePoints(points, query))
	if _, err := s.Compact(ctx, base.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	assert(s.AggregateRollup(ctx, query, time.Minute))
	raw, err := s.Query(ctx, query.Query)
	if err != nil || len(raw) != 2 {
		t.Fatal("legacy raw failure sample removed")
	}
}
