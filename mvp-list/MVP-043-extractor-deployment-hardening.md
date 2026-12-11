# MVP-043: 完成提取器部署、文档和端到端加固

- Protocol: `mvp-list/v1`
- State: `VERIFIED`
- Estimate: `0.5 developer-day`
- Estimate rationale: 在功能完成后补齐运行时依赖、示例配置和跨层验证。
- Dependencies: MVP-040, MVP-042

## Outcome

生产容器和部署配置具备运行提取脚本的全部依赖，关键链路有可重复的端到端验证证据。

## Context

当前 Alpine 运行镜像没有 Python 3。项目规约要求运行配置、开发配置和示例配置同步更新。

## In Scope

- 运行镜像安装 `python3`。
- 更新开发配置、部署示例和共享目录说明。
- 增加一个最小示例脚本及调用参数说明。
- 运行后端全量相关测试、前端构建和关键链路集成测试。
- 记录共享卷、权限、并发和安全边界。

## Out of Scope

- 独立沙箱执行服务。
- 真实 SingGuard 内网联调。

## Implementation Notes

- 共享目录需要所有实例可读写并采用 `ReadWriteMany`。
- 示例脚本仅用于验证调用契约，不依赖第三方 Python 包。

## Acceptance Criteria

- [x] 生产镜像运行时可执行 `python3 --version`。
- [x] 开发与部署配置都声明脚本目录、解释器和限额。
- [x] 示例脚本能够通过自定义参数读取 `%{body_file}` 并输出合法文本。
- [x] 后端相关测试、前端 typecheck/build 均通过。
- [x] 部署文档说明共享卷、权限、删除引用和 fail-open 行为。

## Verification Plan

- `go test ./internal/...`
- `pnpm --dir frontend run build`
- `docker build -f Dockerfile .`

## Completion Evidence

| Type | Command or path | Result |
|---|---|---|
| Example | `python examples/security-extractors/body_file_example.py --body-file examples/security-extractors/body_file_example.py --output-format json_string` | PASS；读取 `%{body_file}` 等价文件并输出 JSON string |
| Test | `go test ./internal/domain ./internal/config ./internal/service`; `go test ./internal/handler ./internal/server/routes`; `go test ./internal/handler/admin -run 'TestSecurityExtractor|TestGroupSecurity'`; `go test ./cmd/server` | PASS |
| Build | `pnpm --dir frontend run build` | PASS |
| Build | `docker build -f Dockerfile --build-arg NODE_IMAGE=docker.m.daocloud.io/library/node:24-alpine --build-arg GOLANG_IMAGE=docker.m.daocloud.io/library/golang:1.26.4-alpine --build-arg ALPINE_IMAGE=docker.m.daocloud.io/library/alpine:3.21 -t sub2api:extractor-verify .` | PASS；完整多阶段镜像构建成功 |
| Runtime | `docker run --rm --entrypoint python3 sub2api:extractor-verify --version` | PASS；输出 `Python 3.12.16` |
| Build hardening | `.dockerignore`, `Dockerfile`, `deploy/Dockerfile`, `frontend/pnpm-workspace.yaml`, `frontend/pnpm-lock.yaml` | 排除本地缓存；固定 pnpm 11.9.0；修复 overrides 与 frozen lockfile 不一致 |
| Note | `go test ./internal/...` | 本批相关包通过；既有 `TestObservabilityQuerySampledConcurrencyHeatmapUsesPersistedPeak` 因 `coding-group`/`coding` 期望不一致失败，与本功能无关 |

## Execution Notes

首次直连 Docker Hub 构建因当前网络无法访问 registry 而失败；改用 Daocloud 镜像源参数后完成构建。Docker daemon 已启动并完成容器内运行时验证。
