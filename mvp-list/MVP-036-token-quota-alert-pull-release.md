# MVP-036: 接入默认拉取链路并移除主动推送

- Protocol: `mvp-list/v1`
- State: `VERIFIED`
- Estimate: `1 day`
- Estimate rationale: 需要完成默认依赖注入、旧代码删除、配置/文档迁移和端到端验收。
- Dependencies: `MVP-034`, `MVP-035`

## Outcome

生产默认链路按配置把低额度告警写入数据库；外部服务通过 claim 接口领取。Sub2API 不再包含接口 M 地址、推送 Token、HTTP dispatcher 或主动 POST 逻辑。

## Context

`MVP-034` 完成数据库记录，`MVP-035` 完成领取接口。本 MVP 清理旧的主动推送实现，并验证完整拉取生命周期。

## In Scope

- 默认运行链路注入告警仓储。
- Tokenstat 写入成功后挂载非阻塞阈值 observer。
- 额度重置服务调用数据库 `ResolveActive`。
- 删除 `QuotaAlertDispatcher` 及其测试。
- 删除 `endpoint/token/timeout_seconds` 配置和旧 HTTP 发送说明。
- 更新部署配置、README、设计状态和消费接口文档。
- 验证“写入 PENDING → claim → 重置 RESOLVED → 再次阈值写入新 PENDING”完整链路。
- 验证 claim TTL 到期产生 `EXPIRED`，同规则可再次生成告警。

## Out of Scope

- 公网部署和隧道重建。
- M 服务实现。
- 历史记录管理页面。

## Implementation Notes

- 关闭告警时不启动后台 worker、不挂载 observer。
- observer 使用有界队列；队列满时丢弃本次评估并记录 warning。
- 仓储错误保持 fail-open。
- 旧 Redis 告警键不再读取或写入，等待自然过期。

## Acceptance Criteria

- [x] 默认配置关闭时不写告警表，也不启动告警 worker。
- [x] 启用后 Tokenstat 成功写入会生成 `PENDING` 告警。
- [x] 外部 claim 后记录变为 `CLAIMED`，重置后变为 `RESOLVED`。
- [x] 重置后再次达到阈值可立即生成新的 `PENDING` 告警。
- [x] 领取超时后记录变为 `EXPIRED`，可再次生成告警。
- [x] 代码、配置和文档中不再存在主动发送接口 M 的运行路径。
- [x] 全量相关单测、race、后端构建和 MVP 文档校验通过。

## Verification Plan

```powershell
cd backend
go test -p 1 -tags=unit ./internal/config ./internal/repository ./internal/handler ./internal/server/routes ./internal/service ./internal/service/tokenstat -count=1
go test -race -p 1 -tags=unit ./internal/service -run "QuotaAlert"
go build ./cmd/server
```

## Completion Evidence

| Type | Command or path | Result |
|---|---|---|
| Disabled runtime | `TestQuotaAlertDisabledRuntimeDoesNotEvaluate` | PASS: disabled configuration accepts no observer work and writes no alert |
| Full pull lifecycle | `TestQuotaAlertEndToEndPipelineClaimResetAndRetrigger` | PASS: Tokenstat write creates PENDING, claim creates CLAIMED, reset resolves it, next write creates a new PENDING alert |
| Claim expiry re-arm | `TestQuotaAlertCanRetriggerAfterClaimExpiry` | PASS: claimed record becomes EXPIRED and the same rule becomes PENDING again |
| Preflight rejection | `TestQuotaAlertPreflightRejectionEnqueuesAlertWithoutUsageWrite` | PASS: an enforced quota rejection queues an alert even though no successful usage event exists |
| Runtime wiring | `backend/cmd/server/wire.go`, `wire_gen.go`, `service/quota_alert_runtime.go` | PASS: database store is wired to observer and reset clearer |
| Push removal | Production code/config search | PASS: no `QuotaAlertDispatcher`, push endpoint/token/timeout configuration or dispatcher file remains |
| Full relevant tests | `go test -p 1 -tags=unit ./internal/config ./internal/repository ./internal/service ./internal/handler ./internal/server/routes ./internal/service/tokenstat -count=1` | PASS |
| Race detector | `CGO_ENABLED=1 go test -race -p 1 -tags=unit ./internal/service -run "QuotaAlert" -count=1` | PASS |
| Migration tests | `go test -p 1 ./migrations -count=1` | PASS |
| Server route tests | `go test -p 1 -tags=unit ./internal/server -run "RBAC\|Route\|Router" -count=1` | PASS |
| Backend build | `go build ./cmd/server` | PASS |
| MVP document validation | Manual checklist | PASS after final progress update |

## Execution Notes

最终语义为 claim 即交付，外部服务负责之后的通知持久化与重试。本轮未启动服务或执行公网联调。
