package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service/observability"
	"github.com/stretchr/testify/require"
)

type concurrencyHeatmapNameLoaderStub struct {
	names     map[int64]string
	dimension string
	ids       []int64
}

func (s *concurrencyHeatmapNameLoaderStub) LoadSnapshotRollup(context.Context, time.Time, time.Time, observability.Bucket, observability.Filter) (ObservabilitySnapshotRollup, error) {
	return ObservabilitySnapshotRollup{}, nil
}

func (s *concurrencyHeatmapNameLoaderStub) LoadSnapshotSeries(context.Context, time.Time, time.Time, observability.Bucket, observability.Filter, string, []int64, []string) ([]SnapshotSeriesBucket, error) {
	return nil, nil
}

func (s *concurrencyHeatmapNameLoaderStub) LoadSnapshotDimensionNames(_ context.Context, dimension string, ids []int64) (map[int64]string, error) {
	s.dimension = dimension
	s.ids = append([]int64(nil), ids...)
	return s.names, nil
}

type concurrencyHeatmapQuerierStub struct {
	result ConcurrencyHistoryResult
}

func (s concurrencyHeatmapQuerierStub) QueryHistory(context.Context, ConcurrencyHistoryFilter) (ConcurrencyHistoryResult, error) {
	return s.result, nil
}

func TestConcurrencyHeatmapResolvesAccountNamesAndPreservesOverLimitPeak(t *testing.T) {
	start := time.Date(2026, 12, 7, 8, 0, 0, 0, time.UTC)
	sampleAt := start.Add(2 * time.Minute)
	loader := &concurrencyHeatmapNameLoaderStub{names: map[int64]string{42: "claude-pro-01"}}
	concurrency := concurrencyHeatmapQuerierStub{result: ConcurrencyHistoryResult{
		Available: true,
		Rows: []ConcurrencyHistoryRow{{
			WindowSeconds: 300, BucketStart: start, SampleKind: ConcurrencySampleKindAccount,
			AccountID: 42, PeakRatioActual: 309, PeakRatioLimit: 250,
			PeakRatioSampleAt: sampleAt, FirstSampledAt: sampleAt, LastSampledAt: sampleAt,
		}},
	}}
	service := NewObservabilityQueryService(loader, concurrency)

	response, err := service.Heatmap(context.Background(), ObservabilityQueryRequest{
		Window: observability.Window1h, Bucket: observability.Bucket5m,
		Start: start, End: start.Add(10 * time.Minute),
		GroupBy: "account_id", ValueKind: "sampled_concurrency",
	})
	require.NoError(t, err)
	require.Equal(t, "account_id", loader.dimension)
	require.Equal(t, []int64{42}, loader.ids)
	require.Equal(t, "claude-pro-01", response.RowNames["42"])
	require.Len(t, response.Cells, 2)
	require.Equal(t, 309, response.Cells[0].ActualConcurrency)
	require.Equal(t, 250, response.Cells[0].ConcurrencyLimit)
	require.InDelta(t, 1.236, response.Cells[0].Value, 0.001)
}
