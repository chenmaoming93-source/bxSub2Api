# 日志文件接收接口联调文档

- 接口版本：v1
- 更新日期：2026-11-27
- 调用方：aiwork、orange 或其他受信任的内部服务
- 服务端：Sub2API

## 1. 接口概览

```http
POST {SUB2API_BASE_URL}/api/v1/integrations/log-files/ingest
```

调用方上传一个文件，服务端将该文件的原始字节追加到：

```text
/var/log/iba/aiwork/info.log
```

服务端不会在文件内容中增加时间、IP、用户名、文件名、批次号、分隔线或 JSON 信封。

该接口不属于浏览器管理端 API，不使用登录 Cookie 或 JWT。调用方必须使用独立的 Bearer token。

## 2. 服务端启用配置

配置默认关闭：

```yaml
log_ingest:
  enabled: true
  access_token: ""
  dir: "/var/log/iba/aiwork"
  active_file: "info.log"
  backup_file: "info.log.1"
  max_file_bytes: 104857600
  max_upload_bytes: 104857600
  min_free_bytes: 1073741824
  requests_per_minute: 120
```

建议通过环境变量提供 token：

```bash
export LOG_INGEST_ENABLED=true
export LOG_INGEST_ACCESS_TOKEN="$(openssl rand -hex 32)"
```

`LOG_INGEST_ACCESS_TOKEN` 至少 32 字节，且不能包含空白字符。

部署要求：

- `/var/log/iba/aiwork` 必须是持久化目录。
- 目录应由 Sub2API 运行用户写入，并由日志易运行用户读取。
- 只允许一个 Sub2API 实例写该目录。
- 跨主机调用时应使用 HTTPS 或受控内网。

## 3. 请求格式

### 3.1 请求头

```http
Authorization: Bearer <LOG_INGEST_ACCESS_TOKEN>
Content-Type: multipart/form-data; boundary=<boundary>
```

`boundary` 由 multipart 客户端自动生成。

接口不要求也不校验以下业务元数据：

- 客户端 IP
- 用户名
- 主机名
- 原始文件名
- 来源系统名称

调用方不需要把这些信息写入上传文件。

### 3.2 multipart 请求体

请求体必须只包含一个名为 `file` 的文件 part。

正确：

```text
multipart/form-data
└── file: <日志文件原始内容>
```

错误：

- 没有 `file` part。
- 有两个或更多文件。
- 除 `file` 外还包含其他普通字段。
- 使用 `application/octet-stream`、`text/plain` 等非 multipart 类型发送整个请求。

上传文件名仅由 multipart 元数据携带，服务端不会用于确定本地路径。

## 4. curl 联调示例

Linux/macOS：

```bash
export SUB2API_BASE_URL="http://127.0.0.1:8080"
export LOG_INGEST_ACCESS_TOKEN="<32字节以上的token>"

curl --fail-with-body -sS \
  -X POST \
  -H "Authorization: Bearer ${LOG_INGEST_ACCESS_TOKEN}" \
  -F "file=@/tmp/error.log" \
  "${SUB2API_BASE_URL}/api/v1/integrations/log-files/ingest"
```

Windows PowerShell：

```powershell
$env:SUB2API_BASE_URL = "http://127.0.0.1:8080"
$env:LOG_INGEST_ACCESS_TOKEN = "<32字节以上的token>"

curl.exe --fail-with-body -sS `
  -X POST `
  -H "Authorization: Bearer $env:LOG_INGEST_ACCESS_TOKEN" `
  -F "file=@C:\path\to\error.log" `
  "$env:SUB2API_BASE_URL/api/v1/integrations/log-files/ingest"
```

成功响应：

```json
{
  "code": 0,
  "message": "success"
}
```

返回 HTTP 200 时，文件内容已经追加并完成 `fsync`。

## 5. 文件内容规则

- 按上传文件的原始字节追加。
- 不脱敏、不解析、不转码。
- 不补换行。
- 如果原文件末尾没有换行，也不会添加。
- 空文件返回成功，但不会向活动日志增加字节。
- 多行堆栈、JSONL、中文和混合文本均保持原样。

## 6. 大小、频率和轮转

默认限制：

| 项目 | 默认值 |
| --- | --- |
| 单次上传文件上限 | 100 MiB，`104857600` 字节 |
| HTTP 请求体上限 | 上传上限 + 64 KiB multipart 开销 |
| 活动文件轮转阈值 | 100 MiB |
| 每个来源 IP 的请求速率 | 120 次/分钟 |

轮转规则：

1. 当前 `info.log` 大小加本次上传大小不超过 100 MiB：直接追加。
2. 预计会超过 100 MiB：
   - 删除旧 `info.log.1`；
   - 将 `info.log` 重命名为 `info.log.1`；
   - 创建新的 `info.log`；
   - 将本次文件内容追加到新 `info.log`。

正式日志文件始终使用小写：

```text
/var/log/iba/aiwork/info.log
/var/log/iba/aiwork/info.log.1
```

目录中最多保留这两个正式日志文件。

## 7. 错误响应

所有错误均使用项目标准 envelope：

```json
{
  "code": 401,
  "message": "INVALID_ACCESS_TOKEN"
}
```

客户端应以 HTTP 状态码作为主判断，`message` 用于排查具体原因。

| HTTP | `message` | 含义 | 调用方处理 |
| --- | --- | --- | --- |
| 400 | `INVALID_MULTIPART` | multipart 非法、存在额外字段或多个文件 | 修复请求，不重试 |
| 400 | `MISSING_FILE` | 缺少名为 `file` 的文件 part | 修复请求，不重试 |
| 401 | `INVALID_ACCESS_TOKEN` | token 缺失、格式错误或无效 | 修复凭证，不重试 |
| 404 | `NOT_FOUND` | 服务端未启用该功能 | 联系管理员启用 |
| 413 | `PAYLOAD_TOO_LARGE` | 请求体或文件超过限制 | 拆分或缩小文件 |
| 415 | `UNSUPPORTED_CONTENT_TYPE` | 不是 multipart/form-data | 修复请求 |
| 429 | `RATE_LIMITED` | 超过每分钟上传次数 | 按 `Retry-After` 秒数等待后重试 |
| 503 | `LOG_INGEST_UNAVAILABLE` | 服务端 handler 未正确初始化 | 保留文件并告警 |
| 503 | `STORAGE_UNAVAILABLE` | 临时文件、追加、重命名或 `fsync` 失败 | 保留文件并退避重试 |
| 507 | `INSUFFICIENT_STORAGE` | 磁盘可用空间低于 `min_free_bytes` | 保留文件，通知管理员清理磁盘 |

429 响应示例：

```http
HTTP/1.1 429 Too Many Requests
Retry-After: 1
Content-Type: application/json
```

```json
{
  "code": 429,
  "message": "RATE_LIMITED"
}
```

## 8. 客户端重试建议

推荐流程：

1. 将待上传错误日志改名或移动到独立的 `.uploading` 文件。
2. 上传该文件。
3. 仅收到 HTTP 200 且响应 `code=0` 后删除本地 `.uploading` 文件。
4. 收到 429 时按 `Retry-After` 等待。
5. 收到 500、503、507 时指数退避并保留文件。
6. 收到 400、401、404、413、415 时停止自动重试，记录告警并等待修复。

注意：本接口不接收批次号，也不在日志文件中写入去重标识。如果服务端已成功落盘但客户端没有收到响应，客户端重试可能产生重复日志。调用方应按“至少一次”语义处理。

## 9. 联调检查清单

- [ ] 服务端 `log_ingest.enabled=true`。
- [ ] `LOG_INGEST_ACCESS_TOKEN` 已配置且至少 32 字节。
- [ ] `/var/log/iba/aiwork` 已创建并正确挂载。
- [ ] Sub2API 运行用户可写目录，日志易用户可读文件。
- [ ] 服务端防火墙允许调用方访问 Sub2API 端口。
- [ ] 使用 `curl` 上传测试文件返回 HTTP 200。
- [ ] `info.log` 内容与测试文件逐字节一致。
- [ ] 文件末尾无换行时，服务端没有自动补换行。
- [ ] 调用方只在成功响应后删除本地待上传文件。
