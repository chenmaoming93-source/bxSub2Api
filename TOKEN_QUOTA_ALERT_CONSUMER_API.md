# Token 限额告警消费接口文档

外部通知服务通过以下接口领取告警。接口不提供 ACK/NACK。

## 鉴权

```http
Authorization: Bearer <token_quota_alert.consumer_token>
```

`token_quota_alert.consumer_token` 为空时，服务端自动复用
`external_api_key_provisioning.access_token`。

## 领取告警

```http
POST /api/v1/integrations/token-quota-alerts/claim
Content-Type: application/json
```

```json
{
  "limit": 100,
  "claimed_ttl_seconds": 1800
}
```

响应：

```json
{
  "code": 0,
  "message": "success",
  "data": {
    "items": [
      {
        "alert_id": 1001,
        "event_id": "f42d5c2f0d8f...",
        "user_id": "user42@example.com",
        "rule": {
          "id": 18,
          "name": "研发用户日限额",
          "projection_id": 7,
          "mode": "ENFORCE",
          "metric_code": "total_tokens",
          "period_type": "D",
          "limit": 1000000,
          "threshold_percent": 20
        },
        "period": {
          "type": "D",
          "start": "2026-11-30T00:00:00+08:00",
          "end": "2026-12-01T00:00:00+08:00"
        },
        "quota": {
          "limit": 1000000,
          "used": 850000,
          "remaining": 150000,
          "used_percent": 85,
          "remaining_percent": 15
        },
        "dimensions": {
          "user_id": 42,
          "group_id": 7,
          "upstream_model": "claude-sonnet-4-5"
        }
      }
    ]
  }
}
```

`user_id` 字段返回用户邮箱，便于下游直接识别和通知用户；数据库内部仍使用数值用户 ID 关联。

## 领取语义

- 只有 `PENDING` 告警会被领取。
- 领取成功后记录变为 `CLAIMED`，以后不会再次返回。
- 领取时设置 `expires_at = claimed_at + claimed_ttl_seconds`。
- `expires_at` 到期后记录视为 `EXPIRED`，允许同规则产生新告警。
- 不提供 ACK、NACK 或重新派发。

## 下游处理要求

```text
每 10-30 秒 claim
→ 收到告警
→ 立即写入本地可靠队列
→ 逐条发送通知
```

- 领取接口返回后，Sub2API 不再管理该告警的发送结果。
- 外部服务应在领取后立即持久化本地任务，避免进程崩溃导致告警丢失。
- 外部服务自行负责通知失败重试。
- 建议使用 `alert_id` 或 `event_id` 作为通知渠道的幂等键。

## 时间参数

- `limit` 最大为 `100`。
- `claimed_ttl_seconds` 默认 `1800`，允许范围 `60-3600`。

## 错误响应

| HTTP | 说明 |
| --- | --- |
| 400 | 参数非法 |
| 401 | Token 无效 |
| 503 | 数据库暂不可用 |
