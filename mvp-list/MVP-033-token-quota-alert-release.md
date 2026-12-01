# MVP-033: 接入默认 Tokenstat 链路并完成告警联调验收

- Protocol: `mvp-list/v1`
- State: `VERIFIED`
- Estimate: `1 day`
- Estimate rationale: 需要完成依赖注入、默认 AsyncPipeline 接线、配置示例、端到端测试和运行说明。
- Dependencies: `MVP-031`, `MVP-032`

## Outcome

生产启动路径能够按配置启用低额度告警，Tokenstat 实际写入后自动通知接口 M，重置后再次达到阈值仍可告警，并具备完整配置示例和运行验收。

## Context

`MVP-031` 和 `MVP-032` 已完成核心逻辑。本 MVP 将其挂入默认运行链路并验证配置关闭、启用和故障隔离。

## In Scope

- 在 `provideDynamicTokenStatisticsBootstrap` 中创建并挂载告警服务。
- 将告警清理器挂到 `QuotaResetService`。
- 在 `deploy/config.example.yaml` 增加完整配置。
- 增加启动失败日志，区分未启用、配置错误和运行中发送失败。
- 增加端到端测试：Tokenstat 写成功、mock M 收到一次、重置清键、再次阈值触发第二封。
- 补齐操作说明和限制。

## Out of Scope

- 前端配置页面。
- 数据库迁移。
- M 自动重试和 M 侧幂等。

## Implementation Notes

- 配置关闭时不创建后台 worker，也不设置 AsyncPipeline observer。
- 配置启用但 tokenstat 未启用时记录明确 warning。
- 告警服务停止时由现有 cleanup 调用。
- 所有错误保持 fail-open。

## Acceptance Criteria

- [x] 默认配置关闭时不创建 worker、不调用 M。
- [x] 启用后默认 Tokenstat AsyncPipeline 写入成功会触发告警。
- [x] 同一规则 30 分钟内只调用 M 一次。
- [x] `dedupe_ttl_seconds` 到期后可再次触发。
- [x] 重置成功后无需等待 TTL，可立即再次触发。
- [x] 示例配置和文档说明清晰。
- [x] 全量相关单测、race、构建和 MVP 文档校验通过。

## Verification Plan

```powershell
cd backend
go test -tags=unit ./internal/service ./internal/service/tokenstat ./internal/config
go test -race -tags=unit ./internal/service -run "QuotaAlert|Dispatcher"
go build ./cmd/server
```

使用 httptest mock M 完成一次“告警 → 重置 → 再次告警”的端到端验证。

## Completion Evidence

| Type | Command or path | Result |
|---|---|---|
| Default path wiring | `cmd/server/wire.go` + generated Wire | PASS: alert runtime is constructed, observer attached to default AsyncPipeline, reset clearer attached to QuotaResetService |
| Disabled behavior | Runtime/config tests + guarded Start/TryObserve | PASS: disabled config starts no workers and callback returns without delivery |
| End-to-end cycle | `TestQuotaAlertEndToEndTokenstatWriteResetAndRetrigger` | PASS: Tokenstat write triggers M, clearing reset claim triggers a second distinct alert |
| Examples | `deploy/config.example.yaml`, `deploy/README.md` | PASS: fields, HTTP success semantics, no-retry behavior and reset re-arm documented |
| Full focused tests | `go test -p 1 -tags=unit ./internal/config ./internal/service/tokenstat ./internal/service -count=1` | PASS |
| Race detector | `CGO_ENABLED=1 go test -race -p 1 -tags=unit ./internal/service -run "QuotaAlert\|Dispatcher"` | PASS |
| Backend build | `go build ./cmd/server` | PASS |

## Execution Notes

第一期不要求 M 返回重置结果，只要求 HTTP 2xx。
