# MVP-035: 提供无 ACK 的告警领取接口

- Protocol: `mvp-list/v1`
- State: `VERIFIED`
- Estimate: `1 day`
- Estimate rationale: 需要新增独立消费鉴权、参数校验、原子领取事务和接口契约测试。
- Dependencies: `MVP-034`

## Outcome

外部通知服务可使用独立 Bearer Token 调用领取接口，原子取得待处理告警。领取成功后记录变为 `CLAIMED`，不会再被重复返回；系统不提供 ACK/NACK。

## Context

现有 integrations 路由共用外部供应接口 Token。告警消费者需要独立凭据，因此领取接口必须使用单独的鉴权中间件和配置。

## In Scope

- 新增 `POST /api/v1/integrations/token-quota-alerts/claim`。
- 新增 `consumer_token` 鉴权；未启用返回 404，错误 Token 返回 401。
- 请求支持 `limit` 和 `claimed_ttl_seconds`，并受配置上限约束。
- 事务内先更新超时领取记录，再使用 `FOR UPDATE SKIP LOCKED` 锁定待领取记录。
- 把选中的记录更新为 `CLAIMED`，设置 `claimed_at/expires_at` 后返回。
- 响应使用项目统一信封，返回规则、周期、额度、阈值和实际维度。
- 配置移除旧推送字段，加入消费 Token、领取上限、默认领取 TTL 和保留天数。

## Out of Scope

- ACK、NACK 或重新派发接口。
- 消费端本地队列和通知重试实现。
- 通知渠道管理。

## Implementation Notes

- `claimed_ttl_seconds` 允许范围为 60-3600 秒；`limit` 必须为正且不超过 `max_claim_limit`。
- 请求省略参数时使用配置默认值。
- Token 比较使用常量时间比较，日志不得输出 Token。
- 单个领取请求成功后即视为交付完成。

## Acceptance Criteria

- [x] 未启用时领取接口不可见，错误或缺失 Token 返回 401。
- [x] 合法请求只返回 `PENDING` 记录，并在提交后变为 `CLAIMED`。
- [x] 已领取记录不会在后续 claim 中再次返回。
- [x] 超时领取记录会先变为 `EXPIRED` 并释放活动键。
- [x] 参数越界返回 400，空队列返回成功空列表。
- [x] 响应包含 `alert_id`、`event_id`、用户、规则、周期、额度和维度。
- [x] 路由、配置、聚焦单测和后端构建通过。

## Verification Plan

```powershell
cd backend
go test -p 1 -tags=unit ./internal/config ./internal/handler ./internal/server/routes ./internal/repository ./internal/service -run "QuotaAlert|Claim|IntegrationRoutes"
go build ./cmd/server
```

## Completion Evidence

| Type | Command or path | Result |
|---|---|---|
| Separate authentication | `internal/server/routes/integrations_test.go` | PASS: consumer token succeeds; missing/wrong token 401; disabled route 404; provisioning token cannot satisfy consumer auth |
| Claim contract | `internal/handler/token_quota_alert_handler_test.go` | PASS: nested response fields match the documented envelope; second claim returns an empty list |
| User email projection | Repository + handler tests | PASS: claim joins `users.email` and returns it in the `user_id` response field; numeric fallback remains for missing email |
| Parameter validation | Handler table test | PASS: limit 101/-1 and TTL 59/3601 or unknown/trailing JSON return 400 |
| Atomic repository protocol | `internal/repository/token_quota_alert_repo_test.go` | PASS: expiry update, `FOR UPDATE SKIP LOCKED`, transition to CLAIMED and empty queue commit |
| No ACK/NACK | Integration route test | PASS: only `/claim` is registered under `/token-quota-alerts` |
| Config migration | `internal/config/token_quota_alert_config_test.go` | PASS: consumer token/max claim/default TTL/retention defaults and validation |
| Shared credential fallback | `TestTokenQuotaAlertConsumerTokenFallsBackToExternalProvisioningToken` | PASS: empty `consumer_token` reuses external provisioning token; an explicit dedicated token still takes precedence |
| Focused tests | `go test -p 1 -tags=unit ./internal/config ./internal/repository ./internal/service ./internal/handler ./internal/server/routes ./internal/service/tokenstat -run "TokenQuotaAlert\|QuotaAlert\|QuotaReset\|IntegrationRoutes" -count=1` | PASS |
| Backend build | `go build ./cmd/server` | PASS |

## Execution Notes

不提供 ACK/NACK；消费者领取后应立即持久化本地任务。外部 MySQL 的 `FOR UPDATE SKIP LOCKED` 行为通过 SQL 协议单测覆盖，本轮未执行真实 MySQL 集成测试。
