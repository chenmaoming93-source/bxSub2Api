# Token 限额低余额告警设计

- 状态：Implemented
- 日期：2026-11-30
- 目标：用户剩余 Token 额度达到阈值时写入数据库，由外部通知服务主动拉取
- 关键变化：Sub2API 不再主动调用外部接口 M

说明：当前已按本文完成拉取模型迁移。代码不再包含主动推送接口 M 的地址、Token、HTTP dispatcher 或发送配置。

## 1. 最终链路

```text
Tokenstat 使用量成功写入 Redis
  → 异步检查当前用户命中的限额规则
  → 剩余额度达到阈值
  → 写入 token_quota_alerts 表
  → 外部通知服务定时拉取待处理告警
  → 外部服务自行完成通知
```

Sub2API 只负责产生和保存告警，不发送邮件、不调用 M、不管理外部通知渠道。

## 2. 触发条件

Tokenstat `AsyncPipeline` 成功写入 Redis 后，通过 observer 异步检查：

```go
decisions := tokenstat.CheckDefaultQuota(ctx, event.OccurredAt, event.Dimensions)
```

请求在调度前因限额被拒绝时不会产生成功使用量事件，因此动态限额检查命中
阈值时也会把实际请求维度异步入队评估。这样可覆盖额度在告警功能启动前
已经用尽、或从余额直接跨过阈值后被拒绝的情况。

对每条匹配规则计算：

```text
remaining = max(limit - used, 0)
remaining_percent = remaining / limit * 100
```

满足以下条件时落库：

```text
remaining_percent <= configured_remaining_percent_threshold
```

第一期过滤：

- `metric_code == total_tokens`
- 规则包含 `user_id`；既支持具体用户，也支持 `user_id` 通配规则
- 默认只处理 `ENFORCE`
- `limit > 0`

日、周、月规则独立判断，各自生成告警记录。

## 3. 告警表

```sql
CREATE TABLE token_quota_alerts (
  id BIGINT AUTO_INCREMENT PRIMARY KEY,
  event_id CHAR(64) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci NOT NULL,
  user_id BIGINT NOT NULL,
  rule_id BIGINT NOT NULL,
  rule_name VARCHAR(255) NOT NULL DEFAULT '',
  projection_id BIGINT NOT NULL,
  metric_code VARCHAR(64) NOT NULL,
  rule_mode VARCHAR(16) NOT NULL,
  period_type CHAR(1) NOT NULL,
  period_start DATETIME(3) NOT NULL,
  period_end DATETIME(3) NOT NULL,
  quota_limit BIGINT NOT NULL,
  quota_used BIGINT NOT NULL,
  quota_remaining BIGINT NOT NULL,
  remaining_percent DECIMAL(7,4) NOT NULL,
  threshold_percent DECIMAL(7,4) NOT NULL,
  dimension_json LONGTEXT NOT NULL,
  alert_status VARCHAR(16) NOT NULL,
  active_key VARCHAR(128) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci NULL,
  claimed_at DATETIME(3) NULL,
  expires_at DATETIME(3) NULL,
  created_at DATETIME(3) NOT NULL,
  resolved_at DATETIME(3) NULL,
  expired_at DATETIME(3) NULL,
  UNIQUE KEY uk_token_quota_alert_event (event_id),
  UNIQUE KEY uk_token_quota_alert_active (active_key),
  KEY idx_token_quota_alert_claim (alert_status, created_at),
  KEY idx_token_quota_alert_user_period (user_id, period_type, period_start)
);
```

`dimension_json` 保存本次请求实际命中的维度，例如：

```json
{
  "user_id": 42,
  "group_id": 7,
  "upstream_model": "claude-sonnet-4-5"
}
```

不能直接把规则中的通配符写入该字段。

## 4. 状态

| 状态 | 含义 |
| --- | --- |
| `PENDING` | 待外部服务领取 |
| `CLAIMED` | 外部服务已领取，不再重复返回 |
| `RESOLVED` | 额度已经重置，告警结束 |
| `EXPIRED` | 领取后超过配置 TTL，可产生新告警 |

只有 `PENDING` 会被领取。

## 5. 30 分钟去重

去重键：

```text
active_key = rule_id + ":" + period_type + ":" + period_start_unix + ":" + actual_user_id
```

只允许一个 active 告警：

```text
PENDING / CLAIMED  -> active_key 非空
RESOLVED / EXPIRED -> active_key = NULL
```

### 5.1 新告警写入

事务内执行：

1. 将同一 `active_key` 且 `expires_at <= now` 的 `CLAIMED` 记录标记为 `EXPIRED`，同时清空 `active_key`。
2. 尝试插入新的 `PENDING` 记录。
3. 若唯一键冲突，说明 30 分钟窗口内已有活动告警，跳过。

因此：

- 30 分钟内最多一个活动告警。
- 30 分钟后如果用户仍然低额度，可以产生新告警。
- 并发用量事件不会插入重复告警。

### 5.2 重置额度时

额度重置成功后：

```sql
UPDATE token_quota_alerts
SET alert_status = 'RESOLVED',
    active_key = NULL,
    resolved_at = NOW(3)
WHERE user_id = ?
  AND rule_id IN (...)
  AND period_type = ?
  AND period_start = ?
  AND alert_status IN ('PENDING', 'CLAIMED');
```

下一次用户再次达到阈值时，因为 `active_key` 已为空，可以立即插入新告警，不必等待 30 分钟。

## 6. 外部服务接口

外部服务通过 integration Bearer Token 调用。

### 6.1 领取告警

```http
POST /api/v1/integrations/token-quota-alerts/claim
Authorization: Bearer <consumer-token>
Content-Type: application/json
```

请求：

```json
{
  "limit": 100,
  "claimed_ttl_seconds": 1800
}
```

服务端行为：

在一个数据库事务内：

1. 将 `expires_at <= now` 的 `CLAIMED` 记录标记为 `EXPIRED`，清空 `active_key`。
2. 使用 `SELECT ... FOR UPDATE SKIP LOCKED` 选取最多 `limit` 条 `PENDING`。
3. 更新为 `CLAIMED`，设置 `claimed_at=now`、`expires_at=now+claimed_ttl_seconds`。
4. 提交事务并返回告警列表。

如果数据库不支持 `SKIP LOCKED`，第一批只允许一个消费实例运行。

响应：

```json
{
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
```

claim 响应中的 `user_id` 是用户邮箱；数据库中的 `user_id` 仍保持数值类型。

`limit` 最大 100，`claimed_ttl_seconds` 限制在 60-3600 秒。

领取成功后不再重复返回同一 `alert_id`。不提供 ACK/NACK。

## 7. 外部服务处理流程

```text
每 10-30 秒 claim
  → 逐条发送通知
  → 成功或失败均由外部服务自行记录
```

外部服务应当：

- 通知渠道尽量用 `event_id` 或 `alert_id` 做发送侧幂等。
- 领取后立即把记录保存到本地可靠队列。
- 外部服务领取后崩溃可能丢失本次通知，这是无 ACK 模型的明确取舍。

## 8. 配置

```yaml
token_quota_alert:
  enabled: false
  remaining_percent_threshold: 20
  dedupe_ttl_seconds: 1800
  queue_size: 256
  worker_count: 1
  include_observe_rules: false
  consumer_token: "" # 为空时复用 external_api_key_provisioning.access_token
  max_claim_limit: 100
  default_claimed_ttl_seconds: 1800
  retention_days: 90
```

不再需要主动推送用的 `endpoint`、HTTP Token、timeout 和 retry 配置。

## 9. 代码改动

从当前主动推送实现迁移为拉取模型：

1. 增加 SQL migration 和运维归档脚本：`token_quota_alerts`。
2. `QuotaAlertService` 改为异步写数据库，不再投递 HTTP dispatcher。
3. 删除主动推送 dispatcher 和相关配置。
4. 增加原生 SQL 告警仓库：
   - `InsertIfNoActive`
   - `ClaimPending`
   - `ResolveAfterReset`
5. `QuotaResetService` 成功后调用 `ResolveAfterReset`，替换 Redis DEL。
6. 增加 integration consumer 鉴权和 claim 路由。
7. 保留 Tokenstat AsyncPipeline observer。

原 Redis `quota_alert` 去重逻辑已删除，旧键自然过期即可。

## 10. 失败处理

- Tokenstat Redis 写入失败：不生成告警。
- 告警落库失败：记录 warning，不影响 Tokenstat。
- 外部服务未拉取：记录保持 `PENDING`。
- 外部服务领取后崩溃：不会重新返回该告警；外部服务应在 claim 后立即持久化本地任务。
- 请求因限额被拒绝：限额检查会异步入队评估，不要求先产生一次成功使用量写入。
- 通知失败：由外部服务自行重试，Sub2API 不重新派发。
- 额度重置：活动告警标记为 `RESOLVED`，不再返回。
- 定时清理 `RESOLVED/EXPIRED` 且超过 `retention_days` 的历史记录。

## 11. 验收

- 达到阈值后数据库生成 `PENDING` 告警。
- 30 分钟内同规则/周期不生成第二条活动告警。
- 30 分钟后仍低额度可生成第二条。
- 外部 claim 返回待通知列表并设置 `expires_at`。
- 成功 claim 后告警不再返回。
- claim 后超过 TTL 记录为 `EXPIRED`，允许产生新告警。
- 重置成功后告警变为 `RESOLVED`。
- 重置后再次达到阈值可立即生成新告警。
- Sub2API 不再主动调用外部接口。
- 告警落库失败不影响用户请求和 Tokenstat 计数。
