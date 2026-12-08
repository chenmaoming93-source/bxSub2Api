package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	maxGroupUserUsageRangeDays   = 366
	defaultGroupUserUsagePage    = 1
	defaultGroupUserUsagePageLen = 100
	maxGroupUserUsagePageLen     = 1000
)

var ErrInvalidGroupUserUsageRequest = infraerrors.BadRequest("INVALID_REQUEST", "invalid group user usage request")

// ExternalGroupUserUsageInput is the normalized input accepted by the group
// user usage service. Missing StartTime and EndTime together mean the current
// calendar day in Timezone.
type ExternalGroupUserUsageInput struct {
	GroupName string
	StartTime *time.Time
	EndTime   *time.Time
	Timezone  string
	Page      int
	PageSize  int
}

type ExternalGroupUserUsageSummary struct {
	UserCount           int64 `json:"user_count"`
	RequestCount        int64 `json:"request_count"`
	InputTokens         int64 `json:"input_tokens"`
	OutputTokens        int64 `json:"output_tokens"`
	CacheCreationTokens int64 `json:"cache_creation_tokens"`
	CacheReadTokens     int64 `json:"cache_read_tokens"`
	TotalTokens         int64 `json:"total_tokens"`
}

type ExternalGroupUserUsageUser struct {
	UserID              int64     `json:"user_id"`
	Username            string    `json:"username"`
	Email               string    `json:"email"`
	RequestCount        int64     `json:"request_count"`
	InputTokens         int64     `json:"input_tokens"`
	OutputTokens        int64     `json:"output_tokens"`
	CacheCreationTokens int64     `json:"cache_creation_tokens"`
	CacheReadTokens     int64     `json:"cache_read_tokens"`
	TotalTokens         int64     `json:"total_tokens"`
	Percentage          float64   `json:"percentage"`
	FirstRequestAt      time.Time `json:"first_request_at"`
	LastRequestAt       time.Time `json:"last_request_at"`
}

type ExternalGroupUserUsageResult struct {
	GroupID   int64                         `json:"group_id"`
	GroupName string                        `json:"group_name"`
	StartTime time.Time                     `json:"start_time"`
	EndTime   time.Time                     `json:"end_time"`
	Timezone  string                        `json:"timezone"`
	Summary   ExternalGroupUserUsageSummary `json:"summary"`
	Users     []ExternalGroupUserUsageUser  `json:"users"`
	Total     int64                         `json:"total"`
	Page      int                           `json:"page"`
	PageSize  int                           `json:"page_size"`
}

type ExternalGroupUserUsageQueryInput struct {
	GroupID  int64
	Start    time.Time
	End      time.Time
	Page     int
	PageSize int
}

type ExternalGroupUserUsageQueryResult struct {
	Summary ExternalGroupUserUsageSummary
	Users   []ExternalGroupUserUsageUser
}

type ExternalGroupUserUsageReader interface {
	QueryGroupUserUsage(context.Context, ExternalGroupUserUsageQueryInput) (ExternalGroupUserUsageQueryResult, error)
}

// QueryGroupUserUsage returns one row per user with usage-log records in the
// selected group and range. Group membership history is not reconstructed;
// the immutable usage_logs.group_id attribution is authoritative.
func (s *ExternalTokenUsageService) QueryGroupUserUsage(ctx context.Context, input ExternalGroupUserUsageInput) (ExternalGroupUserUsageResult, error) {
	if s == nil || s.lookup == nil {
		return ExternalGroupUserUsageResult{}, fmt.Errorf("external token usage dimension lookup is required")
	}
	groupName := strings.TrimSpace(input.GroupName)
	if groupName == "" {
		return ExternalGroupUserUsageResult{}, ErrInvalidGroupUserUsageRequest
	}
	location := s.location
	if location == nil {
		location = time.Local
	}
	if timezoneName := strings.TrimSpace(input.Timezone); timezoneName != "" {
		loaded, err := time.LoadLocation(timezoneName)
		if err != nil {
			return ExternalGroupUserUsageResult{}, ErrInvalidGroupUserUsageRequest
		}
		location = loaded
	}

	start, end, err := resolveGroupUserUsageRange(input.StartTime, input.EndTime, s.now, location)
	if err != nil {
		return ExternalGroupUserUsageResult{}, err
	}
	page, pageSize, err := normalizeGroupUserUsagePagination(input.Page, input.PageSize)
	if err != nil {
		return ExternalGroupUserUsageResult{}, err
	}
	group, err := s.lookup.FindGroupByName(ctx, groupName)
	if err != nil {
		if errors.Is(err, ErrGroupNotFound) {
			return ExternalGroupUserUsageResult{}, ErrGroupNotFound
		}
		return ExternalGroupUserUsageResult{}, fmt.Errorf("find group user usage group: %w", err)
	}
	if s.groupUsers == nil {
		return ExternalGroupUserUsageResult{}, fmt.Errorf("external group user usage reader is not configured")
	}
	queryResult, err := s.groupUsers.QueryGroupUserUsage(ctx, ExternalGroupUserUsageQueryInput{
		GroupID: group.ID, Start: start, End: end, Page: page, PageSize: pageSize,
	})
	if err != nil {
		return ExternalGroupUserUsageResult{}, fmt.Errorf("%w: %v", ErrTokenUsageUnavailable, err)
	}
	users := make([]ExternalGroupUserUsageUser, 0, len(queryResult.Users))
	for _, user := range queryResult.Users {
		if queryResult.Summary.TotalTokens > 0 {
			user.Percentage = float64(user.TotalTokens) * 100 / float64(queryResult.Summary.TotalTokens)
		}
		users = append(users, user)
	}
	return ExternalGroupUserUsageResult{
		GroupID: group.ID, GroupName: group.Name,
		StartTime: start.In(location), EndTime: end.In(location), Timezone: location.String(),
		Summary: queryResult.Summary, Users: users,
		Total: queryResult.Summary.UserCount, Page: page, PageSize: pageSize,
	}, nil
}

func resolveGroupUserUsageRange(startInput, endInput *time.Time, now func() time.Time, location *time.Location) (time.Time, time.Time, error) {
	if startInput == nil && endInput == nil {
		if now == nil {
			now = time.Now
		}
		today := now().In(location)
		start := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, location)
		return start, start.AddDate(0, 0, 1), nil
	}
	if startInput == nil || endInput == nil {
		return time.Time{}, time.Time{}, ErrInvalidGroupUserUsageRequest
	}
	start, end := startInput.In(location), endInput.In(location)
	if !start.Before(end) || end.Sub(start) > maxGroupUserUsageRangeDays*24*time.Hour {
		return time.Time{}, time.Time{}, ErrInvalidGroupUserUsageRequest
	}
	return start, end, nil
}

func normalizeGroupUserUsagePagination(page, pageSize int) (int, int, error) {
	if page == 0 {
		page = defaultGroupUserUsagePage
	}
	if pageSize == 0 {
		pageSize = defaultGroupUserUsagePageLen
	}
	if page < 1 || pageSize < 1 || pageSize > maxGroupUserUsagePageLen {
		return 0, 0, ErrInvalidGroupUserUsageRequest
	}
	return page, pageSize, nil
}
