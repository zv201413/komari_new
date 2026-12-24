package jsonrpc

import (
	"github.com/komari-monitor/komari/pkg/metric"
	"testing"
	"time"
)

func TestPingAverageRepairsLegacyAndMixedRollups(t *testing.T) {
	bucket := time.Now()
	for _, sample := range []struct {
		value float64
		count int
	}{{49.5, 2}, {100, 1}} {
		avg := validPingAverage([]metric.AggregatePoint{{Bucket: bucket, Value: sample.value, Count: sample.count}}, []metric.AggregatePoint{{Bucket: bucket, Value: .5, Count: 2}})
		if avg == nil || *avg != 100 {
			t.Fatalf("valid average %v", avg)
		}
	}
	if avg := validPingAverage([]metric.AggregatePoint{{Bucket: bucket, Value: -1, Count: 2}}, []metric.AggregatePoint{{Bucket: bucket, Value: 1, Count: 2}}); avg != nil {
		t.Fatal("all-failed series reports latency")
	}
}
