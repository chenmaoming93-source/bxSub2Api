# 日志文件接收与本地落盘设计

- 状态：Proposed
- 日期：2026-11-27
- 范围：在现有 Sub2API Go 后端中新增文件上传和本地追加接口
- 日志消费方：日志易

## 1. 最终口径

接口接收一个日志文件，只把文件的原始字节追加到固定文件：

```text
/var/log/iba/aiwork/info.log
```

不添加批次信封、时间、IP、用户名、文件名、分隔线、JSON 字段或其他任何内容。日志易直接读取 `info.log` 和滚动后的 `info.log.1`。

本地最多保留两个文件：

| 文件 | 用途 |
| --- | --- |
| `/var/log/iba/aiwork/info.log` | 当前写入文件 |
| `/var/log/iba/aiwork/info.log.1` | 上一份滚动文件 |

上述文件名全部使用小写。

## 2. 接口

```http
POST /api/v1/integrations/log-files/ingest
Authorization: Bearer <token>
Content-Type: multipart/form-data; boundary=...
```

请求体只接受一个名为 `file` 的文件 part。

- 文件内容按原始字节写入，不做脱敏、解析、编码转换或换行补充。
- 文件末尾没有换行时也不补换行。
- 不把文件名、请求头或客户端信息写入日志文件。
- 空文件允许成功处理，但不写入任何字节。
- 总请求大小和单个文件大小必须受限，默认建议 100 MiB 以下；日常客户端文件建议不超过 512 KiB。

成功响应：

```json
{
  "code": 0,
  "message": "success"
}
```

响应不包含文件路径、批次、IP、用户或其他附加信息。只有文件已经完整追加并 `fsync` 后才返回成功。

错误状态：

| HTTP | 说明 |
| --- | --- |
| 400 | multipart 非法、缺少 `file` part 或包含多个文件 |
| 401 | token 无效 |
| 404 | 接口关闭 |
| 413 | 请求体或文件超过大小上限 |
| 415 | Content-Type 不支持 |
| 429 | 上传频率过高 |
| 503 | 文件打开、追加或 `fsync` 失败 |
| 507 | 磁盘空间不足 |

## 3. 写入与滚动

滚动阈值为 100 MiB，即 `104857600` 字节。

每次请求在追加前执行以下步骤：

1. 获取本地写锁，保证同一时间只有一个请求追加 `info.log`。
2. 将 multipart 文件 part 完整写入同目录下的临时文件。
3. 校验文件大小。
4. 如果 `info.log` 不存在，创建该文件。
5. 如果当前大小加上本次文件大小超过 100 MiB，则执行滚动：
   1. 删除旧的 `/var/log/iba/aiwork/info.log.1`（如果存在）。
   2. 将 `/var/log/iba/aiwork/info.log` 重命名为 `/var/log/iba/aiwork/info.log.1`。
   3. 新建空的 `/var/log/iba/aiwork/info.log`。
6. 将临时文件原始字节追加到新的 `info.log`。
7. 对 `info.log` 执行 `fsync`。
8. 删除临时文件并返回成功。

采用“追加后预计超过阈值就提前滚动”的规则，保证任何单个日志文件都不超过 100 MiB。即使当前文件为 99 MiB、下一批为 2 MiB，也先滚动再写入。

如果单个上传文件本身超过 100 MiB，应直接返回 413，不能生成超过容量上限的日志文件。

## 4. 并发与失败语义

- 使用进程级互斥锁保护追加、检查和滚动，避免两个请求同时写同一个文件。
- 临时文件使用服务端生成的唯一名称，不使用客户端文件名。
- 上传中断时只清理临时文件，不修改 `info.log`。
- 追加或 `fsync` 失败时不返回成功，客户端保留原文件并重试。
- 重试可能产生重复日志，这是“只写原始内容、不增加批次元数据”下的预期取舍。
- 当前方案只支持单实例写本地文件。多实例不能同时向该目录追加。

## 5. 配置

```yaml
log_ingest:
  enabled: false
  access_token: "${LOG_INGEST_TOKEN}"
  dir: "/var/log/iba/aiwork"
  active_file: "info.log"
  backup_file: "info.log.1"
  max_file_bytes: 104857600
  max_upload_bytes: 104857600
  min_free_bytes: 1073741824
  requests_per_minute: 120
```

配置要求：

- `enabled=true` 时 token 必填，建议至少 32 字节。
- 目录、活动文件名和备份文件名由配置文件控制，不接受客户端传入路径。
- `max_upload_bytes` 不得大于 `max_file_bytes`。
- 磁盘剩余空间低于 `min_free_bytes` 时返回 507。
- 生产配置通过环境变量或 Secret 注入 token，接口和日志不得回显 token。

## 6. 文件权限

日志易需要读取文件，建议：

| 对象 | 建议权限 |
| --- | --- |
| `/var/log/iba/aiwork` | `0750` |
| `info.log` | `0640` |
| `info.log.1` | `0640` |

目录所有者为 Sub2API 运行用户，日志易运行用户加入同一读取组。若日志易与程序使用不同机器或独立采集代理，应通过只读挂载或采集代理读取。

## 7. 系统落点

| 位置 | 职责 |
| --- | --- |
| `internal/config/config.go` | 增加 `LogIngestConfig` |
| `internal/handler/log_ingest_handler.go` | multipart 接收和错误响应 |
| `internal/service/log_ingest_service.go` | 临时文件、追加、滚动、`fsync` |
| `internal/server/middleware/log_ingest_auth.go` | Bearer token 校验 |
| `internal/server/routes/integrations.go` | 注册接口和请求体限制 |
| `deploy/config.example.yaml` | 增加配置示例 |

路由位于 `/api/v1/integrations/` 信任边界内，但仍需自己的 token 鉴权、限流和请求体限制。

## 8. 验证

- 正确 multipart 文件会逐字节追加到 `info.log`。
- 文件中的多行堆栈、JSONL、中文和末尾无换行场景均不被修改。
- 上传内容前不出现 IP、用户名、时间戳或分隔线。
- 当前文件为 99 MiB、收到 2 MiB 文件时先滚动再写入。
- 滚动时删除旧 `info.log.1`，当前文件改名后创建新的 `info.log`。
- 任意时刻目录中最多存在 `info.log`、`info.log.1` 和临时上传文件。
- 两个并发请求不会交错过写入内容。
- 上传中断、追加失败、`fsync` 失败时不返回成功。
- 磁盘不足时返回 507，且不写入部分内容。
- 日志易能够持续读取 `info.log`，并能读取滚动后的 `info.log.1`。
