# MVP-029: 实现 100 MiB 双文件轮转与并发安全

- Protocol: `mvp-list/v1`
- State: `VERIFIED`
- Estimate: `1 day`
- Estimate rationale: 需要精确实现阈值判断、旧备份删除、重命名、新文件创建、并发串行化、磁盘检查和故障测试，边界条件较多。
- Dependencies: `MVP-028`

## Outcome

`info.log` 在任一次追加后都不超过 100 MiB；超出前自动滚动为 `info.log.1`，目录中只保留当前文件和上一份文件，并发上传不会交错过写入内容。

## Context

`MVP-028` 只负责接收并原样追加。本 MVP 补齐活动文件容量和并发约束。日志易会持续读取 `/var/log/iba/aiwork/info.log` 和 `/var/log/iba/aiwork/info.log.1`，因此轮转顺序和文件命名必须稳定。

## In Scope

- 使用进程级互斥锁串行化同一 `info.log` 的追加、检查和轮转。
- 默认阈值为 100 MiB，即 `104857600` 字节。
- 在追加前判断 `当前大小 + 本次文件大小 > 阈值`；满足条件时先轮转。
- 轮转顺序为：删除旧 `info.log.1`、将 `info.log` 重命名为 `info.log.1`、创建新的 `info.log`。
- 单个上传文件超过 100 MiB 时返回 413。
- 目录中除临时文件外，只允许出现 `info.log` 和 `info.log.1`。
- 写入前检查 `min_free_bytes`，空间不足返回 507。
- 写入完成后执行 `fsync`，失败返回 503。
- 提供可注入的文件系统操作，以便用很小的测试阈值验证滚动行为。
- 增加滚动、并发和失败恢复测试。

## Out of Scope

- HTTP 速率限制。
- 客户端上传器改造。
- 按天归档或保留超过两个正式日志文件。
- 多进程或多实例文件锁。

## Implementation Notes

- 测试中应覆盖 `当前 99 MiB + 上传 2 MiB` 的等效小阈值场景，不创建真实 100 MiB 测试数据。
- 删除旧备份时可忽略“文件不存在”，其他删除错误应中止本次写入。
- 重命名失败时不得创建新的活动文件，也不得伪造成功响应。
- 新 `info.log` 必须以 `O_CREATE` 创建并保持 `0640`。
- 临时文件不计入“两个正式文件”的保留数量，但请求结束后必须清理。
- 优先使用单进程互斥锁；验收中不宣称支持多实例。

## Acceptance Criteria

- [x] 下一次追加将超过阈值时，先删除旧 `info.log.1`，再滚动当前文件。
- [x] 任意成功请求后 `info.log` 大小都不超过配置阈值。
- [x] 单个上传超过阈值时返回 413，不创建或滚动日志文件。
- [x] 轮转完成后只存在一个 `info.log.1`，不存在 `.2` 或其他归档文件。
- [x] 两个并发上传的内容顺序可以不同，但字节不会交错。
- [x] 上传中断不会修改 `info.log`；追加或 `fsync` 失败返回 503。
- [x] 可用空间低于阈值时返回 507，且不写入部分内容。
- [x] 服务重启后可以继续向已有 `info.log` 追加并正确判断剩余容量。
- [x] 聚焦测试和 race 检查通过。

## Verification Plan

```powershell
cd backend
go test -tags=unit ./internal/service ./internal/handler ./internal/server/routes -run "LogIngest|Rotation|Concurrent"
go test -race -tags=unit ./internal/service -run "LogIngest"
go build ./cmd/server
```

测试使用 `t.TempDir()` 和小阈值，验证滚动顺序、双文件保留、并发不交错及失败不返回成功。

## Completion Evidence

| Type | Command or path | Result |
|---|---|---|
| Threshold rotation | `TestLogIngestServiceRotatesAtConfiguredLimit` | PASS: old backup removed, active renamed to `info.log.1`, new `info.log` receives upload |
| Exact threshold | `TestLogIngestServiceDoesNotRotateAtExactLimit` | PASS: `size + upload == limit` appends into active file without rotation |
| File cap | Rotation and upload-limit tests | PASS: successful files stay within threshold; single upload over 100 MiB equivalent limit returns too-large |
| Backup retention | Rotation filesystem assertion | PASS: only `info.log` and `info.log.1` remain after staging cleanup |
| Concurrent commits | `TestLogIngestServiceSerializesConcurrentCommits` | PASS: 12 concurrent payloads are appended contiguously without byte interleaving |
| Restart | `TestLogIngestServiceContinuesExistingFileAfterRestart` | PASS: a new service instance appends to the existing active file |
| Disk floor | Service and handler tests | PASS: insufficient space returns service error and HTTP 507 without appending |
| Sync failure | `TestLogIngestServiceReportsSyncFailure` | PASS: fsync error maps to storage failure and the endpoint returns 503 |
| Rename failure | `TestLogIngestServiceRenameFailurePreservesActiveLog` | PASS: active file remains unchanged |
| Focused tests | `go test -tags=unit ./internal/service ./internal/handler ./internal/server/routes -run "LogIngest" -count=1` | PASS |
| Race detector | `CGO_ENABLED=1 go test -race -tags=unit ./internal/service -run LogIngest -count=1` | PASS |
| Full related tests | `go test -tags=unit ./internal/config ./internal/handler ./internal/server/middleware ./internal/server/routes ./internal/service -count=1` | PASS |
| Backend build | `go build ./cmd/server` | PASS |

## Execution Notes

`100m` 按 100 MiB 解释。轮转采用“预计将超过上限就提前滚动”，以确保文件上限成立。
