# SingGuard 信息提取脚本

## 配置

分组安全检查配置可以引用共享脚本目录中的一个不可变脚本版本：

```json
{
  "extractor": {
    "enabled": true,
    "script_id": "extractor-0123456789abcdef0123456789abcdef",
    "script_sha256": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
    "timeout_ms": 300
  }
}
```

脚本保存在所有 Gateway 实例共享的 `/app/data/security-extractors`。目录必须可写，
并应使用支持多实例同时读写的共享卷。

## 调用参数

上传脚本时同时提交 JSON 字符串数组形式的参数模板。后端不会经过 shell，每个数组元素
对应一个独立 argv。

```json
[
  "%{script_path}",
  "--body-file",
  "%{body_file}",
  "--protocol",
  "%{protocol}"
]
```

可用占位符：

- `%{script_path}`：脚本绝对路径，模板必须包含。
- `%{body}`：原始请求报文，作为单个 argv 直接传入。
- `%{body_file}`：原始请求报文临时文件路径，适合大请求。
- `%{protocol}`：当前接入协议。
- `%{group_id}`：分组 ID。
- `%{model}`：请求模型。
- `%{request_id}`：请求 ID。

大请求优先使用 `%{body_file}`：后端创建权限受限的临时文件，进程结束后删除。
`%{body}` 适合小请求；Linux 上限为 64KB，Windows 上限为 24KB，超限时后端记录失败并
回退原有安全检查路径。

## 输出格式

后端从 stdout 读取输出，不需要脚本写缓存文件。

`text`：

```text
需要发送给 SingGuard 的纯文本
```

`json_string`：

```json
{"text": "需要发送给 SingGuard 的纯文本"}
```

`json_array`：

```json
["第一条用户输入", "第二条用户输入"]
```

`json_array` 会使用 `\n----\n` 合并。stderr 只用于测试页面和失败日志。

## 失败语义

以下情况记录 `security_check.extractor_failed`，然后回退到原有
`FormatSecurityCheckText`，继续调用 SingGuard：

- Python 不存在或非零退出。
- 超时。
- stdout 非法、包含额外 JSON 值或超过大小限制。
- 脚本文件缺失、哈希不一致或参数展开失败。

合法空输出表示提取器没有产生检查文本，安全检查记为 `skipped`。

## 删除

已被任何分组引用的脚本不能直接删除。先在分组安全检查中替换或关闭脚本引用，
再从脚本库删除。
