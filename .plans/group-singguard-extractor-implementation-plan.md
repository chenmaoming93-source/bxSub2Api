# 分组 SingGuard 信息提取脚本实施计划

## 目标

在现有分组 SingGuard 请求安全检查之前增加可选的信息提取步骤。提取脚本由 Python 3 实现，
通过共享目录上传、删除和测试；分组配置引用脚本并设置超时。脚本成功时，其输出作为
SingGuard 的 `text`；脚本执行失败时记录日志并回退到现有 `FormatSecurityCheckText`，
继续执行原有安全检查。

## 约束

- 不新增数据库表，脚本文件保存在共享存储 `/app/data/security-extractors`；开发环境可配置。
- 脚本源码、调用参数、输出格式和哈希保存在脚本目录内的元数据文件中。
- 分组配置仅保存脚本 ID、SHA-256 和超时。
- 调用参数使用 JSON 字符串数组，不经过 shell。
- 支持占位符：`%{script_path}`、`%{body}`、`%{body_file}`、`%{protocol}`、
  `%{group_id}`、`%{model}`、`%{request_id}`。
- 支持输出格式：`text`、`json_string`、`json_array`。
- 每次上传生成不可变脚本版本；删除已被分组引用的脚本必须拒绝。
- Python 进程必须有超时、并发、输入和输出上限，stdout/stderr 分离。
- 脚本失败不得阻断正常模型调用；安全模型的既有异常策略保持不变。
- 首次覆盖 OpenAI Chat、Anthropic Messages、OpenAI Responses 和 Gemini 请求。

## 运行链路

1. 按分组配置加载安全检查策略。
2. 安全检查和规则均启用且提取器启用时，加载脚本元数据并校验 SHA-256。
3. 模板使用 `%{body_file}` 时创建权限受限的临时请求文件；仅使用 `%{body}` 时作为单个 argv 展开。
4. 以 `python3 <expanded args>` 启动子进程，并在结束后删除临时文件。
5. 捕获有大小上限的 stdout/stderr 和退出码。
6. 按配置输出格式解析并转换为 SingGuard 文本。
7. 失败时写结构化日志并回退 `FormatSecurityCheckText`。
8. 正常进入既有 SingGuard 调用、规则判定和日志采集。

## 管理接口

- `GET /api/v1/admin/groups/security-check/extractor/scripts`
- `POST /api/v1/admin/groups/security-check/extractor/scripts`
- `DELETE /api/v1/admin/groups/security-check/extractor/scripts/:script_id`
- `POST /api/v1/admin/groups/:id/security-check/extractor/test`

上传使用 multipart，字段包含 `file`、`arguments` 和 `output_format`。

## 验收重点

- 自定义参数和占位符可以正确展开，特殊字符不会发生 shell 注入。
- `text`、`json_string`、`json_array` 均能读取 stdout。
- 非零退出、超时、非法输出和超限输出会回退原格式化路径并记录日志。
- 分组页面可上传、选择、删除脚本，并使用示例请求体测试提取结果。
- Docker 运行镜像包含 Python 3，共享目录在配置和示例中明确。
