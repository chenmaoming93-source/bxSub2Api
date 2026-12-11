# MVP-040: 将提取器接入安全检查并保证 fail-open

- Protocol: `mvp-list/v1`
- State: `VERIFIED`
- Estimate: `1 developer-day`
- Estimate rationale: 需要修改核心判定链路、请求上下文和日志，并保持现有行为兼容。
- Dependencies: MVP-039

## Outcome

启用脚本时，成功输出送入 SingGuard；任何提取失败均记录日志并回退原安全文本。

## Context

`SecurityCheckService.Check` 当前直接调用 `FormatSecurityCheckText`。安全模型自身的超时和
异常策略必须保持不变。

## In Scope

- 向安全检查传递分组 ID、模型和请求 ID 等占位符上下文。
- 在原有文本格式化之前执行脚本提取器。
- 成功非空文本直接进入 SingGuard；合法空文本按 skipped 处理。
- 失败时写 `security_check.extractor_failed` 并调用原格式化逻辑。
- 在结果中暴露输入来源和提取器状态，扩展 handler 日志。
- 更新服务、handler 和回归测试。

## Out of Scope

- 修改 SingGuard 协议、规则阈值或异常动作语义。
- 新增安全日志表字段。

## Implementation Notes

- 保持 `Check` 现有调用兼容，通过可选上下文参数传入元数据。
- 提取器超时使用独立 context，不改写既有 `timeout_ms` 含义。
- 脚本错误不得把最终安全检查结果标记为错误，除非回退格式化也失败。

## Acceptance Criteria

- [x] 提取成功时 SingGuard 收到脚本生成的文本。
- [x] 提取失败时 SingGuard 收到原格式化文本，模型调用不因脚本失败而中断。
- [x] 合法空输出不会调用 SingGuard。
- [x] 失败日志包含 group、script、协议、错误类型和 fallback 标记。
- [x] 原有 SingGuard 规则、超时和异常策略测试全部通过。

## Verification Plan

- `go test ./internal/service ./internal/handler`

## Completion Evidence

| Type | Command or path | Result |
|---|---|---|
| Test | `go test ./internal/domain ./internal/config ./internal/service` | PASS；提取成功、失败回退、空输出跳过和既有 SingGuard 用例通过 |
| Regression | `go test ./internal/handler ./internal/server/routes` | PASS |
| Code | `backend/internal/service/security_check.go`, `backend/internal/handler/security_check_helper.go` | 提取器位于原格式化之前；失败写 `security_check.extractor_failed` 并继续 SingGuard |

## Execution Notes

提取器使用独立超时 context；`Check` 通过可选请求上下文保持既有调用兼容。提取失败不会改写安全检查最终状态。
