# 分组用户 Token 用量 API

## Endpoint

```http
POST /api/v1/integrations/token-usage/query/group-users
Authorization: Bearer <integration-token>
Content-Type: application/json
```

接口使用现有外部集成鉴权和 hardening 中间件。

## Request

```json
{
  "group_name": "claude-code-group",
  "start_time": "2026-12-01T00:00:00+08:00",
  "end_time": "2026-12-08T00:00:00+08:00",
  "timezone": "Asia/Shanghai",
  "page": 1,
  "page_size": 100
}
```

- `group_name` 必填，精确匹配未删除分组名。
- `start_time`、`end_time` 必须同时提供或同时省略，格式为 RFC3339，范围采用左闭右开 `[start_time, end_time)`。
- 两者同时省略时，返回 `timezone` 当天数据；`timezone` 默认使用系统统计时区。
- 自定义范围最大 366 天。
- `page` 默认 1；`page_size` 默认 100，最大 1000。

## Semantics

- 数据源为 `usage_logs`，统计目标 `group_id` 和指定时间范围内的全部用量记录，不按 `actual_cost` 过滤。
- 默认返回范围内在该分组产生过用量记录的用户，不对当前分组成员补零。
- `request_count` 为用量记录数；零 Token 记录也计入请求次数。
- `total_tokens = input_tokens + output_tokens + cache_creation_tokens + cache_read_tokens`。
- 用户按 `total_tokens DESC, user_id ASC` 排序。
- 数据完整性受 `usage_logs` 保留周期限制。

## Response

```json
{
  "code": 0,
  "message": "success",
  "data": {
    "group_id": 12,
    "group_name": "claude-code-group",
    "start_time": "2026-12-01T00:00:00+08:00",
    "end_time": "2026-12-08T00:00:00+08:00",
    "timezone": "Asia/Shanghai",
    "summary": {
      "user_count": 1,
      "request_count": 800,
      "input_tokens": 1200000,
      "output_tokens": 500000,
      "cache_creation_tokens": 150000,
      "cache_read_tokens": 600000,
      "total_tokens": 2450000
    },
    "users": [
      {
        "user_id": 101,
        "username": "alice",
        "email": "alice@example.com",
        "request_count": 800,
        "input_tokens": 1200000,
        "output_tokens": 500000,
        "cache_creation_tokens": 150000,
        "cache_read_tokens": 600000,
        "total_tokens": 2450000,
        "percentage": 100,
        "first_request_at": "2026-12-01T08:15:23+08:00",
        "last_request_at": "2026-12-07T22:40:11+08:00"
      }
    ],
    "total": 1,
    "page": 1,
    "page_size": 100
  }
}
```

无用量时返回 HTTP 200，`summary` 为全零，`users` 为空数组。

## Errors

| HTTP | Message | Condition |
|---|---|---|
| 401 | `INVALID_ACCESS_TOKEN` | 集成 Token 缺失或无效 |
| 400 | `INVALID_REQUEST` | 参数、时间范围、时区或分页非法 |
| 404 | `GROUP_NOT_FOUND` | 分组不存在或已删除 |
| 503 | `TOKEN_USAGE_UNAVAILABLE` | 用量数据库不可用 |
