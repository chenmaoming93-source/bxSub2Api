package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type externalGroupUserUsageReaderStub struct {
	result ExternalGroupUserUsageQueryResult
	err    error
	input  ExternalGroupUserUsageQueryInput
	calls  int
}

func (s *externalGroupUserUsageReaderStub) QueryGroupUserUsage(_ context.Context, input ExternalGroupUserUsageQueryInput) (ExternalGroupUserUsageQueryResult, error) {
	s.calls++
	s.input = input
	return s.result, s.err
}

func TestExternalGroupUserUsageDefaultsToTodayAndComputesPercentage(t *testing.T) {
	location, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err)
	lookup := validExternalTokenLookup()
	lookup.group.Name = "public"
	reader := &externalGroupUserUsageReaderStub{result: ExternalGroupUserUsageQueryResult{
		Summary: ExternalGroupUserUsageSummary{UserCount: 1, RequestCount: 3, TotalTokens: 100},
		Users: []ExternalGroupUserUsageUser{{
			UserID: 1, Username: "alice", Email: "alice@example.com", RequestCount: 3, TotalTokens: 25,
			FirstRequestAt: time.Date(2026, 12, 7, 9, 0, 0, 0, location),
			LastRequestAt:  time.Date(2026, 12, 7, 10, 0, 0, 0, location),
		}},
	}}
	svc := NewExternalTokenUsageService(lookup)
	svc.location = location
	svc.ConfigureGroupUserUsage(reader)
	svc.SetClockForTest(func() time.Time {
		return time.Date(2026, 12, 7, 16, 30, 0, 0, location)
	})

	got, err := svc.QueryGroupUserUsage(context.Background(), ExternalGroupUserUsageInput{GroupName: " public "})
	require.NoError(t, err)
	require.Equal(t, 1, reader.calls)
	require.Equal(t, int64(2), reader.input.GroupID)
	require.Equal(t, time.Date(2026, 12, 7, 0, 0, 0, 0, location), reader.input.Start)
	require.Equal(t, time.Date(2026, 12, 8, 0, 0, 0, 0, location), reader.input.End)
	require.Equal(t, 1, reader.input.Page)
	require.Equal(t, 100, reader.input.PageSize)
	require.Equal(t, "public", got.GroupName)
	require.Equal(t, int64(1), got.Total)
	require.InDelta(t, 25, got.Users[0].Percentage, 1e-9)
}

func TestExternalGroupUserUsageExplicitRangeTimezoneAndPagination(t *testing.T) {
	lookup := validExternalTokenLookup()
	lookup.group.Name = "public"
	reader := &externalGroupUserUsageReaderStub{result: ExternalGroupUserUsageQueryResult{
		Summary: ExternalGroupUserUsageSummary{UserCount: 0},
		Users:   []ExternalGroupUserUsageUser{},
	}}
	svc := NewExternalTokenUsageService(lookup)
	svc.ConfigureGroupUserUsage(reader)
	start := time.Date(2026, 12, 1, 8, 0, 0, 0, time.FixedZone("CST", 8*60*60))
	end := time.Date(2026, 12, 2, 8, 0, 0, 0, time.FixedZone("CST", 8*60*60))

	got, err := svc.QueryGroupUserUsage(context.Background(), ExternalGroupUserUsageInput{
		GroupName: "public", StartTime: &start, EndTime: &end, Timezone: "UTC", Page: 2, PageSize: 25,
	})
	require.NoError(t, err)
	require.Equal(t, start.UTC(), reader.input.Start)
	require.Equal(t, end.UTC(), reader.input.End)
	require.Equal(t, 2, reader.input.Page)
	require.Equal(t, 25, reader.input.PageSize)
	require.Equal(t, "UTC", got.Timezone)
	require.Empty(t, got.Users)
	require.Zero(t, got.Summary.UserCount)
}

func TestExternalGroupUserUsageRejectsInvalidRangesAndPagination(t *testing.T) {
	location := time.FixedZone("CST", 8*60*60)
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, location)
	end := start.Add(time.Hour)
	tooLongEnd := start.AddDate(0, 0, 367)
	tests := []struct {
		name  string
		input ExternalGroupUserUsageInput
	}{
		{name: "missing group", input: ExternalGroupUserUsageInput{}},
		{name: "missing start", input: ExternalGroupUserUsageInput{GroupName: "public", EndTime: &end}},
		{name: "missing end", input: ExternalGroupUserUsageInput{GroupName: "public", StartTime: &start}},
		{name: "empty range", input: ExternalGroupUserUsageInput{GroupName: "public", StartTime: &start, EndTime: &start}},
		{name: "too long", input: ExternalGroupUserUsageInput{GroupName: "public", StartTime: &start, EndTime: &tooLongEnd}},
		{name: "bad timezone", input: ExternalGroupUserUsageInput{GroupName: "public", Timezone: "Not/AZone"}},
		{name: "bad page", input: ExternalGroupUserUsageInput{GroupName: "public", Page: -1}},
		{name: "bad page size", input: ExternalGroupUserUsageInput{GroupName: "public", PageSize: 1001}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			svc := NewExternalTokenUsageService(validExternalTokenLookup())
			svc.location = location
			_, err := svc.QueryGroupUserUsage(context.Background(), test.input)
			require.ErrorIs(t, err, ErrInvalidGroupUserUsageRequest)
		})
	}
}

func TestExternalGroupUserUsageErrors(t *testing.T) {
	lookup := validExternalTokenLookup()
	lookup.groupErr = ErrGroupNotFound
	svc := NewExternalTokenUsageService(lookup)
	svc.location = time.UTC
	_, err := svc.QueryGroupUserUsage(context.Background(), ExternalGroupUserUsageInput{GroupName: "missing"})
	require.ErrorIs(t, err, ErrGroupNotFound)

	lookup = validExternalTokenLookup()
	lookup.group.Name = "public"
	reader := &externalGroupUserUsageReaderStub{err: errors.New("database down")}
	svc = NewExternalTokenUsageService(lookup)
	svc.location = time.UTC
	svc.ConfigureGroupUserUsage(reader)
	_, err = svc.QueryGroupUserUsage(context.Background(), ExternalGroupUserUsageInput{GroupName: "public"})
	require.ErrorIs(t, err, ErrTokenUsageUnavailable)
}
