# Mahoujin Console

Mahoujin AI 生成集群前端。使用 Vue 3、TypeScript、Vite、Pinia 和 Vue Router，无大型 UI 组件库。

## 本地开发

```bash
npm install
npm run dev
```

Vite 将 `/api` 代理到 `http://127.0.0.1:8080`，前端请求基路径为 `/api/v1`。

## 验证

```bash
npm run build
npm test
```

## 实现说明

- API token 存储于 `localStorage` 的 `mahoujin.api.token`，除 `/health` 外的 API 与产物请求均携带 `Authorization: Bearer <token>`。
- 登录通过 `/summary` 验证 token；`/health` 仅用于公开服务可达性检查。
- 任务列表每 5 秒轮询，默认 `limit=100`，支持服务端状态筛选。
- 产物 URL 按同源相对路径处理，使用鉴权 `fetch` 转为 Blob；图片、音频、视频可预览，所有产物均可下载。
- 任务中心只负责查看任务，不提供网页端提交入口；任务标题优先取 input 里的 `title`；图片任务没有 `title` 时用 `prompt` 截断后的文本；都没有时回退到管线名。点击任务名打开详情。
- 列表和网格都提供直接下载首个产物的按钮；多个产物可在详情里逐个下载。
- 音频任务没有真实封面，前端按 job id 用 DiceBear（waves，CC0）生成固定图案作为展示封面；封面只用于界面，不写入产物，也不进入下载文件。
- Pipeline config 要求顶层 JSON 对象，编辑器提供实时校验与格式化。

## 页面

- 集群总览：客户端在线数、资源/任务统计条、按 hostId 展示物理主机互斥与锁定状态、客户端 GPU 占用、最近任务。
- 客户端：按 clientId 展示在线状态、资源数与管线数、每张 GPU 的核心利用率/显存/温度、每个资源的管线、自动发现开关与占用状态；每 10 秒刷新，顶部状态条每 15 秒刷新。
- 资源节点：展示 client 上报的生成资源、搜索、健康筛选与手动健康检查；ComfyUI 资源可显示自动发现的 workflow 管线，YuE2 资源显示自动创建的默认管线、最近发现时间和错误；详情展示模型、workflow、ComfyUI 硬件及 client 实时 GPU 监控。资源只读，增删改在 client 配置中完成。
- 主机安全锁：资源 `blocked=true` 时显示“主机锁定 / 需确认 GPU 空闲”；解锁调用 `POST /hosts/{hostId}/unblock`，必须显式确认 ComfyUI / YuE2 均已实际空闲。
- 管线：管线列表、JSON config 编辑、ComfyUI workflow 模板示例。
- 任务中心：任务轮询、筛选、取消、失败原因与产物管理；列表/网格视图均提供缩略图：图片任务显示真实缩略图，音频任务显示按任务生成的图案封面并可直接播放或停止；点击图片或视频缩略图直接查看大图/播放；点击任务名打开任务详情。视图偏好保存在 `localStorage`。
