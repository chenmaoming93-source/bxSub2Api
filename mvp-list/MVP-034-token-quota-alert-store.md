# MVP-034: 持久化低额度告警并实现数据库去重

- Protocol: `mvp-list/v1`
- State: `VERIFIED`
- Estimate: `1 day`
- Estimate rationale: 需要新增 MySQL 表和原生 SQL 仓储，并把阈值评估结果从 Redis/HTTP 队列改为事务内落库。
- Dependencies: `MVP-031`

## Outcome

用户 Token 剩余额度达到阈值后生成一条 `PENDING` 告警记录。同一规则和统计周期最多只有一条 `PENDING/CLAIMED` 活动告警；领取超时和额度重置都会释放活动占位。

## Context

`MVP-031` 已能评估阈值并生成事件，但旧实现使用 Redis 占位，随后由 `MVP-032` 主动投递接口 M。新需求要求 Sub2API 只保存告警，由外部服务拉取。

设计源为 `TOKEN_QUOTA_REMAINING_ALERT_DESIGN.md`。

## In Scope

- 新增 `token_quota_alerts` MySQL 迁移和 `sqlArchiving` 运维脚本。
- 增加告警记录、状态和仓储接口。
- 实现 `InsertIfNoActive`、`ClaimPending`、`ResolveActive`。
- 活动键固定为 `rule_id:period_type:period_start_unix:actual_user_id`，通配用户规则也按实际用户隔离。
- `PENDING/CLAIMED` 持有活动键；`RESOLVED/EXPIRED` 清空活动键。
- 新告警写入前把已超时的 `CLAIMED` 记录改为 `EXPIRED`。
- 额度重置后把匹配的 `PENDING/CLAIMED` 记录改为 `RESOLVED`。
- 阈值评估改为调用仓储，不再使用 Redis，也不创建 HTTP 发送队列。
- 告警落库失败只记录 warning，不影响 Tokenstat 写入。

## Out of Scope

- 外部领取 HTTP 路由和鉴权。
- 历史数据清理任务。
- 管理端查询页面。

## Implementation Notes

- 使用项目现有 `*sql.DB` 原生 SQL 仓储，避免为单表引入不必要的 Ent 生成代码。
- 插入依赖 `active_key` 唯一键；检测到唯一键冲突时视为已有活动告警，不吞掉其他数据库错误。
- 所有时间由应用生成 UTC 时间，SQL 中显式写入，便于测试和跨数据库会话一致。
- `dimension_json` 保存实际命中的维度值。

## Acceptance Criteria

- [x] 迁移和运维归档脚本定义告警表、活动键唯一索引和领取索引。
- [x] 达到阈值时写入 `PENDING` 记录并保存规则、周期、额度和实际维度。
- [x] 同一活动键已有 `PENDING/CLAIMED` 时不再插入第二条。
- [x] `user_id` 通配规则按实际请求用户分别生成和重置告警。
- [x] 超时 `CLAIMED` 记录会变为 `EXPIRED` 并允许新告警插入。
- [x] 重置会把匹配的活动告警变为 `RESOLVED` 并清空活动键。
- [x] 告警存储失败不会改变 Tokenstat 成功结果。
- [x] 聚焦单测和后端构建通过。

## Verification Plan

```powershell
cd backend
go test -p 1 -tags=unit ./internal/repository ./internal/service ./internal/service/tokenstat -run "QuotaAlert|QuotaReset"
go build ./cmd/server
```

## Completion Evidence

| Type | Command or path | Result |
|---|---|---|
| Schema contract | `migrations/token_quota_alert_migration_test.go` | PASS: idempotent table, event/active unique keys and both claim indexes present |
| Persist and dedupe | `internal/repository/token_quota_alert_repo_test.go` | PASS: first insert succeeds; duplicate active key becomes a no-op; resolve updates active rules |
| Evaluation payload | `internal/service/quota_alert_service_test.go` | PASS: PENDING record carries rule, period, quota and actual dimensions |
| Expiry/reset/retrigger | `TestQuotaAlertCanRetriggerAfterClaimExpiry`, `TestQuotaAlertCanRetriggerImmediatelyAfterReset` | PASS: EXPIRED and RESOLVED both release the active key |
| Wildcard user isolation | `TestQuotaAlertSupportsWildcardUserRulesPerActualUser` | PASS: one wildcard rule generates independent active alerts and reset scope per actual user |
| Fail-open | `TestQuotaAlertStoreFailureIsFailOpen` | PASS: storage error is logged by production code and does not panic the observer |
| Migration tests | `go test -p 1 ./migrations -run "TokenQuotaAlert\|TokenQuotaMigrations" -count=1` | PASS |
| Focused tests | `go test -p 1 -tags=unit ./internal/config ./internal/repository ./internal/service ./internal/handler ./internal/server/routes ./internal/service/tokenstat -run "TokenQuotaAlert\|QuotaAlert\|QuotaReset\|IntegrationRoutes" -count=1` | PASS |
| Backend build | `go build ./cmd/server` | PASS |

## Execution Notes

本 MVP 使用原生 SQL 仓储而不引入 Ent 生成代码；本轮未连接外部 MySQL 执行迁移，已完成迁移内容契约测试。
