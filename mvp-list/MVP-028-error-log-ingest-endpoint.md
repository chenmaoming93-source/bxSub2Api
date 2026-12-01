# MVP-028: 实现安全原样落盘的日志文件接收接口

- Protocol: `mvp-list/v1`
- State: `VERIFIED`
- Estimate: `1 day`
- Estimate rationale: 需要同时完成配置、独立鉴权、integration 路由、multipart 流式接收和逐字节追加，但暂不包含轮转与运维联调。
- Dependencies: `none`

## Outcome

受信任客户端可以通过独立的 Bearer token 上传一个 multipart 文件，系统把文件原始字节追加到 `/var/log/iba/aiwork/info.log`，不附加或修改任何内容。

## Context

当前 integration 路由位于 `backend/internal/server/routes/integrations.go`，统一使用 external API key provisioning 的鉴权，不适合复用于日志上传。现有配置位于 `backend/internal/config/config.go`，HTTP 请求体限制中间件位于 `backend/internal/server/middleware/request_body_limit.go`。

本 MVP 需要先建立一条完整但范围最小的上传链路。活动文件默认为 `/var/log/iba/aiwork/info.log`；测试可通过临时目录覆盖。设计源见 `ERROR_LOG_INGEST_DESIGN.md`。

## In Scope

- 增加默认关闭的 `log_ingest` 配置，包含 token、目录、活动文件名、上传大小上限和文件大小上限。
- 增加独立的日志上传 Bearer token 中间件；功能关闭返回 404，token 无效返回 401。
- 在 `/api/v1/integrations/log-files/ingest` 注册 `POST` 路由，不复用 provisioning token。
- 为该路由应用独立的请求体上限。
- 使用 `Request.MultipartReader()` 流式读取唯一名为 `file` 的文件 part，不接受多个文件。
- 先将上传内容写入服务端生成的临时文件，完成大小校验后追加到 `info.log`。
- 文件内容逐字节追加，不补换行，不增加 IP、用户、时间、文件名、信封或分隔符。
- 空文件返回成功但不写入字节。
- 成功前对 `info.log` 执行 `fsync`；失败时不返回成功。
- 创建目录时使用 `0750`，创建日志文件时使用 `0640`。
- 统一使用项目标准响应 envelope，成功响应只包含 `code` 和 `message`。

## Out of Scope

- 100 MiB 轮转和 `info.log.1` 管理。
- 请求速率限制和磁盘剩余空间检查。
- 修改 aiwork 或 orange 客户端。
- 日志查询、下载、脱敏或解析。
- 多实例共享本地文件。

## Implementation Notes

- 建议新增 `LogIngestConfig`、`LogIngestHandler`、`LogIngestService` 和日志专用鉴权中间件。
- `RegisterIntegrationRoutes` 可增加可空的日志 handler 与独立鉴权参数，避免改变现有 integration 路由的语义。
- 文件路径必须由服务端配置生成，客户端不能传入目录或写入文件名。
- 使用 `http.MaxBytesReader` 和 multipart 文件 part 上限双重限制，避免把大文件整体读入内存。
- 临时文件必须在成功、校验失败和请求中断时清理。
- 文件名大小写固定为 `info.log`。

## Acceptance Criteria

- [x] 配置默认关闭；关闭时路由返回 404，正确 token 可调用，错误或缺失 token 返回 401。
- [x] 上传单个 `file` part 后，目标文件内容与上传文件逐字节一致。
- [x] 多行堆栈、JSONL、中文和末尾无换行内容均不被修改。
- [x] 输出文件中不存在 IP、用户、时间戳、文件名、批次字段或分隔线。
- [x] 空文件返回成功且目标文件不增加字节。
- [x] 缺少文件、多个文件、非法 multipart 返回 400，超限返回 413，非 multipart 返回 415。
- [x] 请求中断或校验失败时只清理临时文件，不留下部分日志内容。
- [x] 聚焦单测、相关包测试和 `go build ./cmd/server` 通过。

## Verification Plan

```powershell
cd backend
go test -tags=unit ./internal/config ./internal/handler ./internal/server/middleware ./internal/server/routes ./internal/service
go build ./cmd/server
```

额外使用 `httptest` 构造 multipart 请求，将配置目录指向临时目录，并逐字节比较源文件和 `info.log`。

## Completion Evidence

| Type | Command or path | Result |
|---|---|---|
| Config defaults | `internal/config/log_ingest_config_test.go` | PASS: disabled by default, fixed directory and `info.log`/`info.log.1`, 100 MiB limits |
| Authentication | `internal/server/middleware/log_ingest_auth.go` + route tests | PASS: disabled returns 404, missing/wrong token returns 401, separate token accepted |
| Raw append | `internal/service/log_ingest_service.go` + service tests | PASS: Chinese, JSONL, multiline stack and missing trailing newline are byte-identical |
| Empty upload | `handler/log_ingest_handler_test.go` | PASS: returns 200 and leaves existing active file unchanged |
| Invalid uploads | Handler tests | PASS: missing/multiple file and malformed multipart return 400, oversize returns 413, non-multipart returns 415 |
| Interrupted upload | Service and handler tests | PASS: active file remains unchanged and staging files are removed |
| Route registration | `internal/server/routes/integrations_test.go` | PASS: exactly one POST `/api/v1/integrations/log-files/ingest` route |
| Focused tests | `go test -tags=unit ./internal/config ./internal/service ./internal/handler ./internal/server/middleware ./internal/server/routes -run "LogIngest\|IntegrationRoutes" -count=1` | PASS |
| Full related tests | `go test -tags=unit ./internal/config ./internal/handler ./internal/server/middleware ./internal/server/routes ./internal/service -count=1` | PASS |
| Backend build | `go build ./cmd/server` | PASS |
| Changed paths | `config.go`, `log_ingest_service.go`, `log_ingest_handler.go`, `log_ingest_auth.go`, integration routes, handler wiring and tests | Implemented |

## Execution Notes

本 MVP 只保证小文件可原样落盘；活动文件接近上限时的行为由 `MVP-029` 补齐。
