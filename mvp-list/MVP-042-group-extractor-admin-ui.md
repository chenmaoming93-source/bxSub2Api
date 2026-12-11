# MVP-042: 在分组安全检查中管理并测试提取脚本

- Protocol: `mvp-list/v1`
- State: `VERIFIED`
- Estimate: `1 developer-day`
- Estimate rationale: 单个弹窗内完成脚本上传、选择、删除、测试和配置保存。
- Dependencies: MVP-041

## Outcome

管理员可以在分组安全检查弹窗中完成脚本上传、参数配置、选择引用、删除和在线测试。

## Context

入口为 `frontend/src/components/admin/group/GroupSecurityCheckModal.vue`，API 集中于
`frontend/src/api/admin/groups.ts`。

## In Scope

- 扩展 TypeScript 配置和脚本 API 类型。
- 增加提取器开关、脚本选择、上传、参数模板、输出格式和超时。
- 增加示例请求体测试区、结果和错误展示。
- 保存分组配置时提交脚本 ID、哈希和超时。
- 上传后可直接测试未保存脚本；删除当前引用前提示。

## Out of Scope

- 在线编辑脚本源码。
- 脚本版本差异比较。

## Implementation Notes

- 参数模板使用 JSON 字符串数组文本框，默认包含 `%{script_path}`。
- 文件输入只接受 `.py`。
- 删除失败时展示后端返回的引用分组。

## Acceptance Criteria

- [x] 弹窗可以加载脚本库并展示可用脚本。
- [x] 上传成功后新脚本可被选择并立即测试。
- [x] 可删除未引用脚本；被引用脚本删除失败时有明确提示。
- [x] 保存后重新打开弹窗能恢复脚本引用和超时。
- [x] 前端类型检查和构建通过。

## Verification Plan

- `pnpm --dir frontend run typecheck`
- `pnpm --dir frontend run build`

## Completion Evidence

| Type | Command or path | Result |
|---|---|---|
| Test | `pnpm --dir frontend exec vitest run src/components/admin/group/__tests__/GroupSecurityCheckModal.spec.ts` | PASS；2 个组件测试覆盖恢复引用、测试、保存和上传后选择 |
| Build | `pnpm --dir frontend run build` | PASS；Vue typecheck + Vite production build |
| Lint | `pnpm --dir frontend run lint:check` | PASS；0 errors，仅既有 `UsageFilters.spec.ts` 未使用变量 warning |
| Code | `frontend/src/components/admin/group/GroupSecurityCheckModal.vue`, `frontend/src/api/admin/groups.ts`, `frontend/src/types/index.ts` | 上传、选择、删除、测试、超时和配置保存已接入 |

## Execution Notes

参数模板使用 JSON 字符串数组文本框，默认采用 `--body-file %{body_file}`，支持 200KB 以上请求；小请求也可显式使用 `%{body}`。被引用脚本的 409 信息由现有 API 错误提示展示。
