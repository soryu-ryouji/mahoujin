# Mahoujin 跨项目协议

`client-heartbeat.v1.schema.json` 定义 `POST /api/v1/client/heartbeat` 的 v1 请求体。`client-heartbeat.v1.example.json` 是 server 与 client 共同使用的契约测试样例。

## 兼容规则

- v1 请求字段、类型、鉴权头和 URL 不允许进行不兼容修改。
- 新增加字段时，接收方必须能继续处理旧请求；否则升级到新的协议版本和 URL。
- client 不导入 server 的 Go module 或 `server/internal` 类型。
- server 与 client 各自维护自己的 DTO，通过契约样例测试防止字段漂移。
- 更换 client 技术栈时，只需实现同一 JSON Schema 和 `Authorization: Bearer <client-token>`。
