# Mahoujin 跨进程协议

## 中心分配与执行机心跳

Web 和调用方通过个人令牌或 `admin_token` 访问 Server 的 `/api/v1`。执行机使用独立的 `client_token` 调用 `POST /api/v1/client/heartbeat`，字段见[心跳 Schema](client-heartbeat.v1.schema.json)。

1. Client 首次同步发送 `clientId`、`hostId`、随机的 32 字节十六进制 `hello`、`proof` 和监控信息，不发送 `resources` 或工作流。省略 `hello`、`proof` 和 `sync` 时仅上报监控，不能替换在线执行节点。认证握手返回 `bootstrap.profile`（资源 ID、类型、端口、上传策略、可选便携包名）、`assigned`、可选 `activating` 和 `proof`。只有 Server 曾确认的版本、或中断在激活确认阶段的完整锁可在重启后恢复。
2. 执行机报告 `workerUrl`、`sync.resource/profileId/binding/ready`、`externalPython`、`installed` 和 `status`，见[心跳示例](client-heartbeat.v1.example.json)。`ready` 只表示本机通过复查；`trustedCode` 仅为 v1 兼容字段，不决定部署权限。每次请求用新的 `hello`，Server 核对 `proof` 与身份、主机、Worker 路由、随机挑战和状态是否匹配。引导和控制响应分别绑定 Client 身份和本轮挑战。详见 [client.go](bundle/client.go)。
3. 目录按 `depends_on` 递归锁定清单摘要。管理员提交根包 ID；尚未缓存时用 `cache:` 前缀的模板 ID 锁定选择及依赖，保存在部署计划的 `cacheRefs`，完成后转入 `assignedRefs`。模板不用于执行、回执或下载授权。Server 默认与上次成功分配合并，`replace: true` 以新集合为准，显式空数组表示清空。最新计划与上次确认的 `assigned` 名称→摘要映射持久化在同一行。首次上线不自动分配。已完成的分配在缓存丢失时可重建；失败或取消不被自动重试。
4. 响应 `sync.pull` 下发完整清单而非差量补丁，`clear` 仅用于显式清空。客户端按文件摘要复用数据，完成节点和模型检查后报告 `draining`，Server 暂停派单并检查在途任务、槽位和主机锁。`sync.activate` 必须匹配当前计划才允许切换。安装回执必须与中心锁完全相同，启用的管线与执行契约由 Server 自己从目录构造。配置变化先排空，收到 `sync.reconfigure` 后重新握手。不会把本地文件或目录扫描结果变成构建输入。

## 资源与程序分发

鉴权使用节点 token。心跳 `proof` 和资源包清单中沿用 v1 名称的 `signature` 是一致性摘要，不是 Server 身份凭据或代码签名。执行机根据 Server 配置核对运行时、插件和依赖的 SHA-256。请使用可信网络或 HTTPS。

`GET /api/v1/client/blobs/{部署ID}/{sha256}` 需要节点 token、单段 Range 和 `X-Mahoujin-Proof`。其他 Client 只可按临时授权提供已装的同摘要缓存，不能下发新版本或独立管线。详见 [Server 目录](../docs/server-catalog.md)、[缓存加速](../docs/lan-deployment.md)、[清单及控制字段](bundle/bundle.go)。

`software` 携带版本、平台和更新状态，响应 `update` 和 `restartReady` 用于独立的 [程序更新](../docs/client-updates.md)。更新包只从 `GET /api/v1/client/updates/{platform}/{sha256}` 下载。

## Server 调用 Client

`POST <workerUrl>/worker/v1/resources/<id>/<操作>`，请求头 `Authorization: Bearer <client_token>`、`X-Mahoujin-Binding: <binding>`。操作限 `check`、`upload`、`submit`、`wait`、`cancel` 和 `download`。具体见 [请求与响应](provider/provider.go)。`binding` 仅用于绑定校验，不替代鉴权。任务固定到不可变的 [管线契约](pipeline.v1.schema.json) 和版本快照。驱动错误区分 `safe`、`retryable`、`terminal` 和 `unknown`；状态不确定时保留主机锁或槽位。下载流以 HTTP 尾部字段 `X-Mahoujin-Complete: 1` 确认完成。

### 等待与生成进度

`wait` 默认仍返回单个 JSON 响应。Server 携带 `jobId` 和 `Accept: application/x-ndjson` 时，新版 Client 可返回同类型的[逐行事件](provider/progress.go)，例如：

```jsonl
{"progress":{"node":"3","value":4,"max":10}}
{"result":{"artifacts":[{"name":"result.png","mediaType":"image/png","reference":"..."}]}}
```

进度为可选快照，`max=0` 表示步数未知。最后一行 `result` 为原响应（含错误分类），未收到结果时连接中断不代表成功。旧版 Client 忽略 `Accept`，Server 根据响应类型兼容读取。ComfyUI 的 `/ws?clientId=<jobId>` 只用于观察当前任务，不传输预览到 Server；断线时仍按 `/history` 和 `/queue` 确认结果。

## 历史清理

管理员可调用 `DELETE /api/v1/clients/{id}` 删除离线 Client 的运行时投影。用户可通过 `DELETE /api/v1/jobs/{id}` 删除自己的终态任务及其产物，管理员可删除任意用户的任务和产物，包括历史无归属任务。管理接口 `POST /api/v1/jobs/prune` 接收 `{"olderThanDays":30,"limit":500}`，按 `finishedAt` 清理全站历史。在线 Client、非终态任务和仍持有恢复名额的任务返回 `409`。清理不会解除主机安全锁，删除前请备份。
