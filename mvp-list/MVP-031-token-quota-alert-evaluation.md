# MVP-031: 生成用户 Token 低额度告警并完成 30 分钟去重

- Protocol: `mvp-list/v1`
- State: `VERIFIED`
- Estimate: `1 day`
- Estimate rationale: 需要扩展配额决策元数据、接入异步统计写入 observer，并实现阈值计算与 Redis 告警占位。
- Dependencies: `none`

## Outcome

Tokenstat 成功写入后，系统能够找出当前用户匹配的日、周、月 Token 限额规则；剩余额度达到阈值时生成告警事件，并用 Redis 保证同一规则在 30 分钟内只生成一次。

## Context

现有 `QuotaDecision` 只有 `RuleID/Used/Limit`，缺少构造可重置告警所需的规则快照和周期。Tokenstat `AsyncPipeline` 在 Redis 写入成功后可增加一个非阻塞 observer。

设计源为 `TOKEN_QUOTA_REMAINING_ALERT_DESIGN.md`。

## In Scope

- 增加默认关闭的 `token_quota_alert` 配置结构和校验。
- 扩展 `QuotaDecision`，携带规则快照、周期起止时间。
- 为 `AsyncPipeline` 增加可选 `UsageObserver`，仅在 Redis 写入成功后调用。
- 新增 `QuotaAlertService` 评估剩余百分比。
- 只处理包含 `user_id` 的 `total_tokens` 规则；默认只处理 `ENFORCE`。
- 使用实际请求命中的维度构造重置信息，不使用规则通配符。
- Redis 去重键为 `rule + period_type + period_start`。
- 去重值为包含 `event_id` 的 JSON，TTL 默认 1800 秒。
- 队列投递接口先用注入的窄接口实现，便于本 MVP 独立测试。

## Out of Scope

- 实际 HTTP 调用接口 M。
- 重置额度后清除 Redis 告警键。
- Wire 接入默认 AsyncPipeline。
- 配置示例和部署文档。

## Implementation Notes

- `QuotaDecision` 增加 `Rule QuotaRule` 和 `Period Period`，调用方按只读快照使用。
- 使用 `SET key value NX EX 1800` 原子占用。
- `event_id` 使用去重键加纳秒时间计算 SHA-256。
- 异步 observer 内部必须 recover，任何告警错误不得影响 Tokenstat worker。
- 如果投递接口返回失败，删除 Redis 去重键。

## Acceptance Criteria

- [x] 剩余 `20.1%` 不触发，`20.0%` 和 `15%` 触发。
- [x] 日、周、月规则分别产生独立告警事件。
- [x] 不包含 `user_id`、非 `total_tokens` 或非允许模式的规则不触发。
- [x] 告警携带规则 ID、周期边界、used/limit/remaining 和实际命中维度。
- [x] 同一规则、周期在 30 分钟内只成功生成一次事件。
- [x] 模拟 30 分钟过期后可以再次生成事件。
- [x] Redis 占位和 observer 失败不影响 Tokenstat 计数。
- [x] 聚焦单测和 `go build ./cmd/server` 通过。

## Verification Plan

```powershell
cd backend
go test -tags=unit ./internal/service/tokenstat ./internal/service -run "QuotaAlert|AsyncPipeline|QuotaDecision"
go build ./cmd/server
```

## Completion Evidence

| Type | Command or path | Result |
|---|---|---|
| Threshold boundaries | `quota_alert_service_test.go` | PASS: 20.1% ignored, 20% and 15% trigger |
| Period isolation | `TestQuotaAlertEvaluatesDailyWeeklyMonthlySeparately` | PASS: D/W/M generate independent events |
| Rule filtering | `TestQuotaAlertSkipsObserveRulesAndMissingUserDimension` | PASS: OBSERVE and non-user rules are skipped |
| Event payload | `TestQuotaAlertEventContainsActualDimensions` | PASS: rule, period, quota and concrete dimensions present |
| Redis dedupe | Concurrent + TTL tests | PASS: 20 concurrent checks produce one claim; FastForward 30m allows another |
| Async observer | `async_pipeline_test.go` | PASS: successful writes invoke observer; panic does not mark write failed |
| Quota metadata | `quota_test.go` | PASS: decisions carry rule snapshot and natural period boundaries |
| Focused tests | `go test -p 1 -tags=unit ./internal/config ./internal/service/tokenstat ./internal/service -run "TokenQuotaAlert\|QuotaAlert\|AsyncPipeline\|QuotaDecision"` | PASS |
| Backend build | `go build ./cmd/server` | PASS |

## Execution Notes

本期只生成告警事件并去重，不发送 HTTP。
