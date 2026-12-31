# GLM Coding Plan 只读额度

桌面网关提供这组读取接口。调用方先完成已有配对，用同一网关的 Authorization 请求头发送 Bearer 凭据。两个路径都相对网关根，不拼接项目或工作区路径。不要在 URL、日志、客户端持久缓存或反馈截图中记录凭据。此接口读取套餐用量，与会话上下文、账单估算、限流报错无关。

## 发现和读取

1. 请求 `GET /capabilities`。协议版本为 1。仅当 `capabilities` 数组包含 `provider-plan-usage` 时显示入口。旧端返回 404、405、501 或未宣告时隐藏入口，不定时重试。项目级能力清单继续按原接口读取。
2. 打开面板时请求 `GET /provider-plan-usage`。仅用户主动刷新时添加 `?refresh=1`。网关只读可信的全局 GLM 连接，不接收客户端指定的地址、账号或密钥。供应商凭据只在 RX 内解析，查询使用固定的两个官方目标并禁用重定向。
3. 按账号别名区分各连接，使用 `queriedAt` 对照服务端查询时间。空列表表示没有适用的连接。某个账号出错不应遮挡其他账号。关闭、切换连接或无权时不继续显示上一个连接的快照。

### 示例响应

```json
{
  "queriedAt": "2027-01-01T05:01:00Z",
  "accounts": [
    {
      "alias": "glm-1234567890abcdef12345678",
      "status": "partial",
      "freshness": "fresh",
      "updatedAt": "2027-01-01T05:00:42Z",
      "code": "",
      "windows": [
        {
          "kind": "five_hour",
          "durationSeconds": 18000,
          "usedPercent": 42.5,
          "remainingPercent": 57.5,
          "amountUnit": null,
          "used": null,
          "remaining": null,
          "total": null,
          "resetAt": null,
          "unknown": ["amounts", "reset"]
        }
      ]
    }
  ]
}
```

## 字段和时效

| 字段 | 解释 |
|---|---|
| alias | 匿名连接别名。以网关身份和连接标识生成。清单重排或轮换供应商密钥不改别名，密钥发生变化时缓存作废。网关重新配对或更改连接身份会改变别名。 |
| status | `ok` 完整、`partial` 部分缺失、`unknown` 无法分类或无可靠读数、`unavailable` 没有可用快照。 |
| code | 成功为空。错误包括 `no_key`、`auth_failed`、`rate_limited`、`timeout`、`parse_error`、`upstream_unavailable` 和 `unsupported`。账号层面错误仍返回 HTTP 200，先检查新鲜度再使用历史值。 |
| updatedAt、freshness | 最近成功时间，未成功为 null。新鲜为 `fresh`，过期刷新失败时为 `stale`，超过十分钟或任何窗口已到重置点时为 `expired`。过期值仅可标作历史，不展示成当前可用额度。 |
| kind、durationSeconds、resetAt | 窗口为 `five_hour`、`weekly` 或 `unknown`。时长为秒。时间统一 ISO 8601 UTC。缺失或无效的时间为 null，不根据顺序猜窗口。 |
| usedPercent、remainingPercent | 已用、剩余百分比，范围 0 到 100。只有合法百分比才可相减。 |
| used、remaining、total、amountUnit | 绝对数和单位可为空。仅保留明确声明为 tokens、requests、credits 且相互一致的量，不能把百分比显示成 token 总数。 |
| unknown | 缺失或不可信的 `window`、`percentage`、`amounts`、`reset`。null 与 0 分开显示。 |

## 权限和限频

现有桌面网关使用单一配对身份，同一网关已获授权的客户端共用访问规则。禁用由宿主 `servepool.json` 的 `deny_plan_usage` 控制。为 true 时不宣告该能力并拒绝直接读取。网关启动时读取配置。两个路径均仅接受带有效 Bearer 头的 GET，拒绝查询串 token，返回内容标记 `no-store`。不引入额外的授权端点。

| HTTP | 客户端动作 |
|---|---|
| 401 | 配对凭据缺失、失效、用错或携带查询串 token。清掉旧数据，要求重新核实配对。 |
| 403 | 已认证，宿主禁止读取。隐藏数据。 |
| 405 | 仅允许 GET。 |
| 429 | 客户端限频，按 Retry-After 秒数等待。同一网络出口的设备可能共享限额。 |
| 503 | 配置暂不可读取。保留可重试的错误状态。 |

服务端按账号合并并发请求。默认缓存 60 秒，`plan_usage_ttl_seconds` 为 1 至 600 秒。手动刷新每账号至少相隔 15 秒，所有客户端共用。每个网络来源地址默认每分钟最多 30 次读取，`plan_usage_per_minute` 为正整数。两项为零或负值时使用默认值。每次上游请求最多 6 秒。单账号失败从 15 秒开始指数退避至 480 秒，遇更长的 Retry-After 则尊重该值。没有可用快照时显示无法获取。旧成功快照只能带时间、状态和错误提示使用。
