# MVP-039: 实现可配置参数模板的 Python 输出执行器

- Protocol: `mvp-list/v1`
- State: `VERIFIED`
- Estimate: `1 developer-day`
- Estimate rationale: 子进程、模板、限额、三种输出格式和测试构成一个完整独立能力。
- Dependencies: MVP-038

## Outcome

后端按脚本元数据展开自定义 argv，创建受限临时输入，并可靠读取 Python stdout。

## Context

示例脚本不能作为固定模板。调用参数、输出格式必须属于脚本版本元数据。实现不得经过
`sh -c`，避免 shell 注入。

## In Scope

- 支持规定占位符的参数展开。
- 支持 `%{body}` argv 和 `%{body_file}` 临时文件两种模式。
- 使用 `exec.CommandContext`、并发限制、最小环境变量和大小受限 buffer。
- 支持 `text`、`json_string`、`json_array` 输出。
- 区分成功空输出、执行错误、超时、非法输出和超限。
- 单元测试覆盖特殊字符、占位符、输出格式和失败分支。

## Out of Scope

- 接入安全检查主链路。
- 后台 API 和页面。
- 独立沙箱 Worker。

## Implementation Notes

- 不自动追加固定参数；模板必须显式包含 `%{script_path}`。
- `%{body}` 作为单个 argv 参数，检测 NUL 和单项长度限制。
- `%{body_file}` 使用权限 `0600` 的临时文件并在执行后删除。
- `%{body}` 的 Linux 单参数上限为 64KB，Windows 上限为 24KB；大请求使用 `%{body_file}`。
- stdout 和 stderr 分别使用有上限的 buffer。

## Acceptance Criteria

- [x] 参数中的空格、换行和 shell 元字符不会被解释为 shell 语法。
- [x] 所有规定占位符可展开，未知占位符被拒绝。
- [x] 三种输出格式均能生成 SingGuard 文本。
- [x] 非零退出、超时、非法 JSON、额外 stdout 和输出超限返回可识别错误。
- [x] 执行器测试在可用 Python 环境下通过。

## Verification Plan

- `go test ./internal/service -run 'Test.*Extractor'`
- `go test ./internal/service`

## Completion Evidence

| Type | Command or path | Result |
|---|---|---|
| Test | `go test ./internal/service -run 'TestSecurity(CheckExtractor|CheckService)|TestParseSecurityExtractor|TestValidateSecurityExtractor' -count=1` | PASS；覆盖占位符、自定义 argv、三种输出、超时、非法输出和限额 |
| Regression | `go test ./internal/domain ./internal/config ./internal/service` | PASS；service 全包 48.9s |
| Code | `backend/internal/service/security_check_extractor.go` | 使用 `exec.CommandContext`，不经过 shell；临时输入权限 `0600`，stdout/stderr 有界 |

## Execution Notes

测试确认 `;`、`$()`、空格和换行仅作为普通 argv 内容处理。大请求通过 `%{body_file}` 传递并验证临时文件清理；`%{body}` 超限时走 fail-open。脚本工作目录固定为共享目录下的 `.tmp`。
