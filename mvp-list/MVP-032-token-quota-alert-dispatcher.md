# MVP-032: 异步发送告警给接口 M 并在重置后解除去重

- Protocol: `mvp-list/v1`
- State: `VERIFIED`
- Estimate: `1 day`
- Estimate rationale: 需要实现有界异步队列、接口 M 单次 HTTP 调用，并让既有额度重置路径清除告警去重键。
- Dependencies: `MVP-031`

## Outcome

告警事件能异步 POST 到接口 M；M 返回 2xx 即视为成功，不自动重试；额度重置成功后可以立即清除该规则的 Redis 告警标记，使同一周期内再次触发时重新发送。

## Context

`MVP-031` 已能生成告警事件并完成 Redis 占位。本 MVP 完成发送和重置后的主动解锁。

## In Scope

- 新增有界异步 channel 和单个发送 worker。
- 使用配置的超时向接口 M 发送 JSON。
- 携带 `Authorization: Bearer` 和 `X-Event-ID`。
- 任意 2xx 视为成功，不解析响应正文。
- 非 2xx、超时、网络错误只记录日志，不自动重试。
- 队列满时删除 Redis 去重键，不阻塞 Tokenstat。
- 给 `QuotaResetService` 增加可选告警清理接口。
- 只对成功重置或 `NO_USAGE` 命中的规则删除告警键。
- 部分成功时只清理成功命中的规则。

## Out of Scope

- M 侧幂等表。
- M 使用 Redis。
- 自动重试。
- 管理端告警页面。

## Implementation Notes

- Dispatcher 通过注入的 HTTP client 便于 mock。
- 关闭时停止 worker，已在队列中的事件可使用短超时处理或丢弃。
- 告警清理接口定义在 tokenstat 包，避免 tokenstat 反向依赖 service 包。
- 重置清理失败只记 warning，不改变重置结果。

## Acceptance Criteria

- [x] 正确配置时，告警事件实际发送到 mock M。
- [x] M 返回 200、201、202 均视为成功。
- [x] M 返回 500 或超时视为失败，且只调用一次。
- [x] 队列满不会阻塞调用方。
- [x] 请求包含 event_id、用户 ID、规则、周期、额度和重置维度。
- [x] 不记录 M Token。
- [x] 成功重置后 Redis 告警键被删除。
- [x] 重置失败不删除告警键。
- [x] race 检查和后端构建通过。

## Verification Plan

```powershell
cd backend
go test -tags=unit ./internal/service ./internal/service/tokenstat -run "QuotaAlert|Dispatcher|Reset"
go test -race -tags=unit ./internal/service -run "QuotaAlert|Dispatcher"
go build ./cmd/server
```

## Completion Evidence

| Type | Command or path | Result |
|---|---|---|
| HTTP delivery | `quota_alert_dispatcher_test.go` | PASS: mock M receives one JSON event with Bearer token and `X-Event-ID` |
| Success statuses | Dispatcher table tests | PASS: 200, 201 and 202 treated as success |
| No retry | 502 test | PASS: M called once; 100ms follow-up still sees one call |
| Queue saturation | `TestQuotaAlertDispatcherRejectsWhenQueueFull` | PASS: second nonblocking enqueue is rejected |
| Reset re-arm | `TestQuotaAlertCanRetriggerImmediatelyAfterResetClear` | PASS: deleting Redis claim allows immediate second alert |
| Partial reset clearing | `TestQuotaResetServiceClearsAlertKeysOnlyForCompletedEntries` | PASS: only RESET and NO_USAGE entries clear rules; FAILED remains |
| Focused tests | `go test -p 1 -tags=unit ./internal/service ./internal/service/tokenstat -run "QuotaAlert\|Dispatcher\|Reset"` | PASS |
| Race detector | `CGO_ENABLED=1 go test -race -p 1 -tags=unit ./internal/service -run "QuotaAlert\|Dispatcher"` | PASS |
| Backend build | `go build ./cmd/server` | PASS |

## Execution Notes

一期采用 at-most-once 发送语义。
