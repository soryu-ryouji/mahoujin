# Mahoujin 跨项目协议

`client-heartbeat.v1.schema.json` 定义 `POST /api/v1/client/heartbeat` 的 v1 请求体。`client-heartbeat.v1.example.json` 是 server 与 client 共同使用的契约测试样例。

## 资源归属

生成资源只在各机器的 client 配置中声明。运行时以 client 的心跳为准：

- 心跳里的 `resources` 是完整集合。server 为 `clientId + resource.id` 派生稳定节点 ID 并 upsert。
- 本次心跳没有出现的资源会被 server 删除；如果该资源仍有运行中任务，则先停用并标记离线，任务结束后再删除。
- `clientId` 超过 30 秒没有心跳时，其全部资源按同样规则移除。
- `agentUrl` 是 server 访问 client 的地址；资源 `baseUrl` 是 client 本机访问地址，仅用于展示。
- `pipelines` 是手动声明的管线，可以为空。`autoPipelines` 为 `true` 时，ComfyUI 资源由 server 通过 agent 读取已保存的 workflow，把可执行的 API Format workflow 导入为管线并关联到该资源，手动与自动管线取并集。自动注册不增加心跳字段之外的协议，结果只存在于 server。

## Client Agent 协议

server 通过 client 的 agent 访问资源，路径固定为：

```text
<agentUrl>/agent/v1/resources/<resourceId>/<资源自身的请求路径与查询串>
```

- 请求头和响应头、状态码、方法、请求体、流式响应原样转发。
- 鉴权头为 `Authorization: Bearer <client-token>`，与心跳使用同一个 token。
- client 只转发配置文件里声明的 `resourceId`；其他 ID 返回 `404`，已停用的资源返回 `503`。
- 转发时移除 `Authorization` 与 `X-API-Key`，避免 client token 泄漏给生成服务。
- `GET <agentUrl>/agent/v1/info` 返回 clientId、hostId 和资源列表，用于排查连通性。

server 的 Provider 仍使用节点 `baseUrl`，该值形如 `<agentUrl>/agent/v1/resources/<resourceId>`。

## 兼容规则

- v1 请求字段、类型、鉴权头和 URL 不允许进行不兼容修改。
- 新 client 仅配置 `provider=comfyui`。旧 client 混合上报时，server 忽略已下线的 `yue2` 资源并在 `warnings` 提示，继续处理 ComfyUI 资源和监控数据。
- `autoPipelines` 是 v1 的可选新增字段；不发送时 server 按手动模式处理，旧 client 不受影响。
- `system`（整机 CPU 使用率与内存占用）同样是 v1 的可选新增字段；旧 client 不发送时 server 与 UI 显示为未采集。
- 新增加字段时，接收方必须能继续处理旧请求；否则升级到新的协议版本和 URL。
- client 不导入 server 的 Go module 或 `server/internal` 类型。
- server 与 client 各自维护自己的 DTO，通过契约样例测试防止字段漂移。
- 更换 client 技术栈时，只需实现同一 JSON Schema、agent 转发协议和 `Authorization: Bearer <client-token>`。
