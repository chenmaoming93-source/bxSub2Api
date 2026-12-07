# MVP-037：提供按分组查询全部用户 Token 用量的 API

- Protocol: `mvp-list/v1`
- State: `VERIFIED`
- Estimate: `1 focused developer-day`
- Estimate rationale: 复用现有分组解析、集成鉴权和 `usage_logs` 索引，主要工作是新增聚合查询、HTTP 契约、依赖注入与定向测试。
- Dependencies: `none`

## Outcome

集成调用方能够提交分组名和可选的起止时间，并通过分页获得该分组内产生过有效用量的全部用户明细、全分组汇总以及请求次数；起止时间同时为空时返回统计时区中的当天数据。

## Context

- 集成路由与鉴权位于 `backend/internal/server/routes/integrations.go`，使用现有 provisioning Bearer Token 和 hardening 中间件。
- 外部 Token 用量服务位于 `backend/internal/service/external_token_usage.go`，已有按分组名解析分组的能力。
- `usage_logs` 保存 `user_id`、`group_id`、请求标识和输入、输出、缓存 Token，并已有 `(group_id, created_at)` 索引。
- 现有 `GetUserBreakdownStats` 支持按 `group_id` 聚合用户，但没有分组名输入、任意时间戳、默认当天和完整分页契约。
- `usage_logs.actual_cost > 0` 是项目现有统计查询排除失败占位记录的约定。
- 不新增数据库表或字段；查询受 `usage_logs` 保留周期限制。

## In Scope

- 新增 `POST /api/v1/integrations/token-usage/query/group-users`。
- 接受 `group_name`、可选 RFC3339 `start_time`/`end_time`、可选 `timezone`、`page` 和 `page_size`。
- 起止时间同时为空时使用请求时区当天 `[00:00, 次日 00:00)`；仅提供一端或范围非法时返回 400。
- 精确解析未删除分组；分组不存在返回 404。
- 返回分组汇总、分页用户明细、每用户请求次数、输入/输出/缓存创建/缓存读取/总 Token、首末请求时间和占比。
- 使用 `usage_logs` 作为唯一统计源，并排除 `actual_cost <= 0` 的失败占位记录。
- 为服务、仓储和 HTTP handler 增加定向测试，并补充接口契约文档。

## Out of Scope

- 当前分组成员补零、成员关系历史还原和 `include_zero_usage`。
- CSV 导出、按日趋势、成本字段和跨分组合并查询。
- 新数据库表、新索引或对历史 `usage_logs` 做回填。
- 管理端独立路由；管理端如需相同能力可复用服务契约。

## Implementation Notes

- 服务层负责默认时间、时区、最大 366 天范围、分页钳制和分组名解析。
- 仓储层执行一次分组汇总查询和一次分页用户查询，避免把整组明细加载到内存。
- 用户明细按 `total_tokens DESC, user_id ASC` 排序，保证分页稳定。
- `request_count` 使用 `COUNT(*)`；`total_tokens` 为输入、输出、缓存创建和缓存读取之和。
- 数据库错误映射为 `503 TOKEN_USAGE_UNAVAILABLE`；无用量返回 200、空数组和零值汇总。

## Acceptance Criteria

- [x] 新路由使用现有集成鉴权，且相同方法/路径只注册一次。
- [x] 合法请求能按分组名返回汇总、用户分页及全部要求的 Token/请求字段。
- [x] 起止时间为空时使用当天；仅一端为空、逆序、无效格式或超过 366 天时返回 400。
- [x] 分组不存在返回 404，数据库不可用返回 503，无数据显示空数组而非错误。
- [x] 查询只统计目标分组、时间范围内 `actual_cost > 0` 的记录，并正确计算总数和百分比。
- [x] 服务、仓储、handler 和路由定向测试通过，后端相关包编译通过。

## Verification Plan

- `cd backend && go test ./internal/service -run 'ExternalGroupUserUsage' -count=1`
- `cd backend && go test ./internal/repository -run 'GroupUserUsage' -count=1`
- `cd backend && go test ./internal/handler -run 'ExternalGroupUserUsage' -count=1`
- `cd backend && go test ./internal/server/routes -run 'IntegrationRoutes' -count=1`
- `cd backend && go test ./internal/service ./internal/repository ./internal/handler ./internal/server/routes -count=1`
- `cd backend && go build ./cmd/server`

## Completion Evidence

> Leave this section empty until work has actually been performed.

| Type | Command or path | Result |
|---|---|---|
| HTTP route and auth | `backend/internal/server/routes/integrations.go`, `integrations_test.go` | PASS: `POST /api/v1/integrations/token-usage/query/group-users` registered once, existing Bearer auth enforced. |
| Service contract | `cd backend && go test ./internal/service -run 'ExternalGroupUserUsage' -count=1` | PASS: default-day resolution, explicit timezone/range, pagination, percentage, invalid request and dependency failure cases. |
| Repository SQL | `cd backend && go test ./internal/repository -run 'GroupUserUsage' -count=1` | PASS: summary/user queries bind group and half-open range, enforce `actual_cost > 0`, and apply page offset. |
| HTTP handler | `cd backend && go test ./internal/handler -run 'ExternalGroupUserUsage' -count=1` | PASS: request parsing, optional times, response fields, 400/404/503 mapping. |
| Route tests | `cd backend && go test ./internal/server/routes -run 'IntegrationRoutes' -count=1` | PASS: route uniqueness, unauthorized rejection and successful authorized response. |
| Related packages | `cd backend && go test ./internal/service ./internal/repository ./internal/handler ./internal/server/routes -count=1` | PASS: all four packages. |
| Backend build | `cd backend && go build ./cmd/server` | PASS. |
| API contract | `docs/group-user-token-usage-api.md` | Documents endpoint, request/response, metric semantics and errors. |
| Documentation packaging | `.gitignore` | Added a narrow exception so the new API contract is tracked while other `docs/*` files remain ignored. |

## Execution Notes

Implemented without schema changes. The query uses the existing `usage_logs(group_id, created_at)` index and follows the repository's existing `actual_cost > 0` success filter, so failed zero-cost placeholder usage rows are excluded from both request and Token totals. Default and requested timezones are resolved in the service, while the handler only parses RFC3339 input.
