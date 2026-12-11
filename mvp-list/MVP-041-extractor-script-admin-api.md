# MVP-041: 增加脚本上传、删除、选择与测试 API

- Protocol: `mvp-list/v1`
- State: `VERIFIED`
- Estimate: `1 developer-day`
- Estimate rationale: 覆盖 multipart、权限、引用检查、测试执行和 handler 单测。
- Dependencies: MVP-038, MVP-039

## Outcome

具备 `groups.update` 权限的管理员可通过后台 API 管理脚本，并用原请求报文测试提取结果。

## Context

管理路由位于 `backend/internal/server/routes/admin.go`。脚本库不使用数据库，但删除前需要扫描
现有分组 JSON 配置避免悬空引用。

## In Scope

- 脚本列表、multipart 上传、删除和测试接口。
- 上传参数数组和输出格式解析与校验。
- 测试接口创建临时请求文件并返回输出、stderr、耗时和回退预览。
- 删除时返回引用脚本的分组列表并拒绝删除。
- 分组安全配置保存前验证脚本存在且哈希一致。
- handler 测试覆盖权限无关的输入校验、成功和冲突路径。

## Out of Scope

- 前端页面。
- 脚本在线源码编辑器。
- 数据库存储。

## Implementation Notes

- 静态脚本路由必须注册在 `/:id` 路由之前或使用无冲突路径。
- 上传字段使用 `file`、`arguments`、`output_format`。
- 测试请求体使用字符串字段 `body`，支持 JSON 和纯文本。

## Acceptance Criteria

- [x] 管理员可列出、上传、删除脚本并获得稳定响应结构。
- [x] 被引用脚本无法删除，409 响应包含引用分组。
- [x] 测试接口成功展示脚本文本和规范化结果，失败展示错误和回退预览。
- [x] 保存启用提取器的分组配置时拒绝不存在或哈希不一致的脚本。
- [x] 相关 handler 和服务测试通过。

## Verification Plan

- `go test ./internal/handler/admin ./internal/service ./internal/server/routes`

## Completion Evidence

| Type | Command or path | Result |
| --- | --- | --- |
| Test | `go test ./internal/handler/admin -run 'TestSecurityExtractor|TestGroupSecurity' -count=1` | PASS；覆盖上传、测试成功/失败、引用删除冲突与无效脚本保存 |
| Regression | `go test ./internal/handler ./internal/server/routes` | PASS |
| Test | `go test ./internal/domain ./internal/config ./internal/service` | PASS |
| Code | `backend/internal/handler/admin/group_security_extractor_handler.go`, `backend/internal/server/routes/admin.go` | multipart 上传、列表、删除、测试和配置引用校验已接入 RBAC 路由 |

## Execution Notes

删除时扫描全部分组 JSON 配置；只要仍有启用引用即返回 409。测试接口返回实际 stdout、stderr、耗时、展开参数和回退预览。
