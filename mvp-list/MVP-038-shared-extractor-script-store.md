# MVP-038: 建立共享目录脚本库与分组脚本配置

- Protocol: `mvp-list/v1`
- State: `VERIFIED`
- Estimate: `1 developer-day`
- Estimate rationale: 覆盖配置类型、目录存储、元数据和引用校验，边界清晰。
- Dependencies: none

## Outcome

管理员可以把 Python 脚本作为不可变版本保存在共享目录，分组安全检查配置可以持久化脚本引用。

## Context

现有分组安全配置保存在 `groups.security_check_config` JSON 中，脚本本身不得进入数据库。
共享目录由所有实例挂载。当前领域配置和前端类型均尚无提取器字段。

## In Scope

- 扩展 `SecurityCheckConfig`，增加启用状态、脚本 ID、SHA-256 和超时。
- 增加部署级脚本目录、Python 路径、大小和并发配置及校验。
- 实现文件系统脚本库：上传、列表、读取、删除和元数据校验。
- 元数据保存参数数组和输出格式，脚本文件使用服务端随机 ID。
- 增加配置和脚本库单元测试，更新 Go/TypeScript 类型和默认值。

## Out of Scope

- Python 子进程执行。
- HTTP API 和前端页面。
- 数据库表或迁移。

## Implementation Notes

- 默认目录为 `./data/security-extractors`，部署示例使用 `/app/data/security-extractors`。
- 目录包含 `<script_id>.py`、`<script_id>.meta.json` 和 `.tmp/`。
- 写入使用临时文件和原子重命名。
- 路径只允许服务端目录内的固定文件，拒绝穿越和符号链接越界。
- 分组配置格式兼容旧 JSON，缺失字段时提取器关闭。

## Acceptance Criteria

- [x] 旧安全配置可反序列化且默认提取器关闭。
- [x] 启用提取器时校验脚本 ID、64 位 SHA-256 和有效超时。
- [x] 脚本库可完成上传、列表、读取和删除，并生成稳定元数据。
- [x] 非法文件名、超大文件、未知输出格式和非法占位符被拒绝。
- [x] 相关 Go 单元测试和配置测试通过。

## Verification Plan

- `go test ./internal/domain ./internal/config ./internal/service`
- `pnpm --dir frontend run typecheck`

## Completion Evidence

| Type | Command or path | Result |
|---|---|---|
| Test | `go test ./internal/domain ./internal/config ./internal/service` | PASS；domain/config 与 service 全包测试通过 |
| Typecheck | `pnpm --dir frontend run typecheck` | PASS |
| Code | `backend/internal/domain/security_check.go`, `backend/internal/config/config.go`, `backend/internal/service/security_check_extractor_scripts.go` | 已实现配置兼容、共享目录脚本库、元数据与文件哈希校验 |

## Execution Notes

目录使用随机不可变脚本 ID，脚本与 sidecar 元数据均采用临时文件和原子重命名；读取时同时校验大小和 SHA-256。实现未新增数据库表。
