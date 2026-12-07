# MVP-030: 完成上传限流、部署配置与端到端验收

- Protocol: `mvp-list/v1`
- State: `VERIFIED`
- Estimate: `1 day`
- Estimate rationale: 需要补齐限流、统一错误行为、部署配置、文件权限说明和真实 HTTP 端到端验收，涉及配置、中间件、路由和运维文档。
- Dependencies: `MVP-028`, `MVP-029`

## Outcome

日志接收接口具备生产可用的限流、错误响应和部署配置，日志易能够持续读取 `info.log`，滚动后的 `info.log.1` 也可读，客户端可以完成真实 multipart 上传验收。

## Context

`MVP-028` 和 `MVP-029` 已实现原样落盘与轮转。本 MVP 聚焦可部署性、滥用防护和跨层验收，不修改日志文件格式。

## In Scope

- 按 token 或来源 IP 增加可配置的上传速率限制，超限返回 429 并带 `Retry-After`。
- 统一 400、401、404、413、415、429、503、507 的行为和标准响应 envelope。
- 在 `deploy/config.example.yaml` 中增加默认关闭的 `log_ingest` 配置。
- 配置默认目录 `/var/log/iba/aiwork`、活动文件 `info.log`、备份文件 `info.log.1`、100 MiB 阈值和上传上限。
- 在部署文档中明确持久化挂载、目录权限、日志易读取组和 token 注入方式。
- 增加真实 HTTP multipart 端到端测试，覆盖正常上传、空文件、超限、未授权和并发请求。
- 增加滚动后可读性验证，确保 `info.log` 与 `info.log.1` 都由日志易运行用户读取。
- 增加运维说明：单实例限制、重试可能重复、磁盘不足时客户端应保留本地文件。

## Out of Scope

- 修改 aiwork 或 orange 客户端。
- 日志查询、下载或管理页面。
- 日志脱敏、结构化转换或在线索引。
- 多实例共享卷的分布式锁。

## Implementation Notes

- 限流可复用现有内存限流基础设施，但配置和状态必须与 provisioning 路由隔离。
- 如果部署在可信代理后，来源 IP 只能使用现有 `server.trusted_proxies` 配置得到的 `ClientIP()`。
- 示例配置不得包含真实 token。
- 端到端测试应将配置目录改为临时目录；生产路径验收作为单独人工命令执行。
- 日志易读取验证应比较实际 UID/GID 和权限，而不是只断言配置文本存在。

## Acceptance Criteria

- [x] 超过配置速率的请求返回 429，且响应包含 `Retry-After`。
- [x] 400、401、404、413、415、429、503、507 均有稳定状态码和标准 envelope。
- [x] 示例配置默认关闭，包含固定目录、`info.log`、`info.log.1` 和 100 MiB 阈值。
- [x] 部署文档明确 `/var/log/iba/aiwork` 必须是持久化目录且只能由单实例写入。
- [x] 目录权限允许日志易读取，文件内容不因权限操作被重写或修改。
- [x] httptest 端到端上传后 `info.log` 与源文件逐字节一致。
- [x] 轮转后 `info.log.1` 可读取，且新 `info.log` 可继续接收上传。
- [x] 文档明确超时重试可能重复写入，因为日志文件内不保存批次去重信息。
- [x] 全部相关单测、race 检查、后端构建通过。

## Verification Plan

```powershell
cd backend
go test -tags=unit ./internal/config ./internal/handler ./internal/server/middleware ./internal/server/routes ./internal/service
go test -race -tags=unit ./internal/service ./internal/server/routes -run "LogIngest"
go build ./cmd/server
```

Linux 部署环境人工验证：

```bash
curl -fsS \
  -H "Authorization: Bearer $LOG_INGEST_TOKEN" \
  -F "file=@/tmp/error.log" \
  http://127.0.0.1:8080/api/v1/integrations/log-files/ingest
stat -c '%U:%G %a %s %n' /var/log/iba/aiwork/info.log /var/log/iba/aiwork/info.log.1
cmp -s /tmp/error.log /var/log/iba/aiwork/info.log
```

## Completion Evidence

| Type | Command or path | Result |
|---|---|---|
| Rate limiting | `log_ingest_rate_limit_test.go` + integration route test | PASS: per-source token bucket returns 429 with non-empty `Retry-After` |
| Error contract | Handler, auth and route tests | PASS: 400, 401, 404, 413, 415, 429, 503 and 507 each have stable status and response envelope |
| Example configuration | `deploy/config.example.yaml` | PASS: disabled by default with fixed path, file names, 100 MiB limits and token placeholder |
| Deployment guidance | `deploy/README.md` | PASS: persistent path, permissions, token injection, single-instance and retry caveats documented |
| Successful HTTP upload | `TestLogIngestHandlerAppendsRawFile` | PASS: multipart upload response is 200 and active file equals source bytes |
| Rotation HTTP flow | `TestLogIngestHandlerRotatesAndContinuesUploading` | PASS: `info.log.1` is readable and new `info.log` accepts subsequent uploads |
| Focused tests | `go test -tags=unit ./internal/handler ./internal/server/middleware ./internal/server/routes -run "LogIngest|IntegrationRoutes" -count=1` | PASS |
| Full related tests | `go test -tags=unit ./internal/config ./internal/handler ./internal/server/middleware ./internal/server/routes ./internal/service -count=1` | PASS |
| Race detector | `CGO_ENABLED=1 go test -race -tags=unit ./internal/service ./internal/server/routes -run LogIngest -count=1` | PASS |
| Backend build | `go build ./cmd/server` | PASS |

## Execution Notes

本 MVP 完成后即可交给 aiwork/orange 或测试客户端接入，但客户端改造仍属于外部仓库工作。
