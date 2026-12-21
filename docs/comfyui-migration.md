# Mahoujin 架构整改计划：统一使用 ComfyUI 执行生成任务

> 本文记录早期 YuE2 迁移工作。当前的资源声明与执行流程见 [v1 执行协议](../contracts/README.md)和[管线文档](../contracts/pipelines.md)。


**状态：E 代码已完成，只使用 ComfyUI 执行新任务。** 旧环境升级前请先执行第 5 节的存量核查。若还有未完成的 YuE2 任务，使用过渡版本 `1b36418` 处理，不能直接切换。本文基于提交 `8e344fb` 的代码审查；路径和命令均以仓库根目录为起点，验收结果见第 8 节。

**目标：保留音频能力，移除 YuE2 独立执行后端。** `provider` 表示调用哪个生成服务，`kind` 表示主要产物类型。`provider=comfyui` 与 `kind=audio` 是有效组合。图片、3D 和音效可以有不同的命名管线，不需要各自实现一套调度协议。

## 1. 实施顺序

| 顺序 | 工作项 | 完成条件 |
|---|---|---|
| P0 · A | 修复 ComfyUI 部分提交后的主机互斥 | 远端仍可能执行时，同主机不接新任务 |
| P1 · B | 统一音频管线校验，打通端到端测试 | 手动创建、编辑、自动发现、生成、下载均可用 |
| P1 · C | 确认歌曲需求，验证替代方案 | 明确不再需要歌曲，或替代工作流已通过实机验收 |
| P1 · D | 停止新增 YuE2 任务，处理存量任务 | 旧任务可查、产物可下，无未处理的 YuE2 任务 |
| P2 · E | 移除 YuE2 运行时代码及配套入口 | 旧客户端不影响 ComfyUI，上线后可回滚 |
| 后续 · F | 固定工作流版本、多机共享管线 | 独立立项，不阻塞本次修复 |

**切换顺序：** A、B 已分别提交，C 已确认。保留 D 的双后端构建和配置，按环境核实存量任务、远端队列和主机锁后再部署 E。空库可直接使用 E。

保留现有 Server / Client 分工：Server 负责调度、幂等、恢复、主机锁和产物持久化；Client 负责心跳、监控和鉴权代理；ComfyUI 负责运行工作流。继续使用单中心 SQLite 和 `provider.Provider` 执行接口。本次不重写调度器，不删除历史 `provider` 字段，不引入新的基础服务。

## 2. A — 修复部分提交后的主机互斥（P0）

**整改前：** ComfyUI 可能返回 HTTP 200，同时包含 `prompt_id` 和非空 `node_errors`。部分输出校验失败不代表其他子图没有入队。原 `Submit` 丢弃编号并返回 `provider.Safe`，调度器按“远端没有接单”结束本地任务，可能提前释放同一 `hostId`。

**修改入口：** [ComfyUI Submit / Cancel](../client/provider/comfyui/client.go)、[错误分类](../contracts/provider/provider.go)、[Scheduler.execute / handleExecutionError / reconcileRunning](../server/internal/scheduler/scheduler.go)。

- [x] 先补回归测试：模拟返回 `{"prompt_id":"p1","node_errors":{"94":{"errors":[{}]}}}`，让 `p1` 保持 running，再提交同主机的任务 B。不能只断言第一个任务返回了错误。
- [x] 将“已接受但部分校验失败”与“确定未接受”分开。`Submit` 同时返回 `prompt_id` 和错误原因；`execute` 将两者一并持久化并交给错误处理函数。
- [x] 有编号时针对该任务取消并确认离队；无法确认时持久化主机锁。已知部分失败的任务不得因重启后读到部分产物而标为成功。复用现有取消与隔离机制，避免在持有提交互斥锁时再次调用会取同一把锁的 `Cancel`。
- [x] 未取得编号且无法确定是否接单时按不确定提交处理，不盲目重试。只有确认未接单的错误才能走 `Safe` 或安全重试路径。

**验收：** 扩展 [client_test.go](../client/provider/comfyui/client_test.go) 和 [scheduler_safety_test.go](../server/internal/scheduler/scheduler_safety_test.go)。

| 模拟场景 | 预期结果 |
|---|---|
| 部分失败，目标仍在队列 | 不重提；同主机 B 等待，其他主机可派单 |
| 取消并确认目标离队 | 原任务失败并保留原因，B 可以执行 |
| 取消超时、队列不可查或清理中重启 | 不提前放行；恢复后继续核实或保持主机隔离 |
| 正常成功、明确拒绝 | 原有成功及安全失败行为不变，不额外锁机 |

## 3. B — 统一 ComfyUI 音频管线（P1）

**整改前：** [自动发现](../server/internal/api/discovery.go) 调用 [PipelineKind](../client/provider/comfyui/kind.go) 识别 `SaveAudio*`，直接同步到 Store。手动 `POST /api/v1/pipelines` 和 `PUT /api/v1/pipelines/{name}` 共用的 [validatePipeline](../server/internal/api/validate.go) 却只允许 ComfyUI 的 `image` 和 `3d`。因此自动导入后，连只改描述也可能保存失败。

- [x] 先用同一份音频工作流分别测试手动创建、更新和自动发现。允许 `comfyui + audio`，保留合法类型、工作流配置、名称以及手动更新时 `provider` / `kind` 不可变的校验。此后 D 阶段已停止 YuE2 新单。
- [x] 统一三条路径的类型规则。自动识别是推断，不要因为自定义输出节点不在内置名单里就拒绝手动指定的合法类型。保留已有 `3d > audio > image` 推断顺序。
- [x] 扩展 [API 集成测试](../server/internal/api/integration_test.go)：经 Client 执行接口提交，模拟 `/history/{id}` 返回 `outputs.*.audio[]`，经 `/view` 下载，断言任务成功、MIME、文件名、内容以及中心下载接口。保留图片和 3D 回归用例。
- [x] 更新 [Server 说明](../server/README.md) 和 [管线页面](../web/src/views/PipelinesView.vue) 的过时提示。向用户说明：自动发现的管线下次同步可能被源文件覆盖；长期修改应更新源文件或另建手动管线。

### 实机验收：生成一次短音效

1. 按 [音效说明](../tools/sfx/README.md) 安装模型，把 [API Format 示例](../tools/sfx/comfyui-stable-audio-sfx.workflow.json) 保存到生成机 `ComfyUI/user/default/workflows/stable-audio-sfx.json`。开启自动发现，等同步或从 Web 手动发现。
2. 按 [Skill 连接说明](../skills/mahoujin/SKILL.md) 设置 `MAHOUJIN_URL` 和 `MAHOUJIN_API_TOKEN`，使用测试环境的管理凭据。以下 PowerShell 命令通过中心提交一次真实任务；若发现名称带后缀，请使用实际名称。

```powershell
$cli = 'skills/mahoujin/scripts/mahoujin.py'
python $cli pipelines --kind audio --provider comfyui
$pipeline = 'comfyui-stable-audio-sfx'
python $cli nodes --pipeline $pipeline
# 确认至少有一个在线、启用且未锁定的匹配节点后再执行
python $cli generate --pipeline $pipeline --input tools/sfx/test.input.json `
  --output-dir "output/sfx-check-$(Get-Date -Format yyyyMMdd-HHmmss)"
```

3. 验收：任务为 `succeeded`，`kind=audio`，示例产物为非空 `sfx-test.mp3`、`audio/mpeg`，Web 可以播放，下载文件可以打开。记录任务 ID 和产物 ID。不要用绕过中心的 `run_workflow.py` 代替验收。
4. 在 Web 另建手动管线进行编辑测试：`config` 填 `{"workflow": <示例 JSON 对象>}`（将占位部分换成实际对象），选择音频（提供者固定为 ComfyUI）。创建后仅改描述再次保存，刷新后确认生效。若要调度手动管线，还需在 Client 资源 `pipelines` 中声明它。

## 4. C — 判断是否可以下线 YuE2（P1）

Stable Audio 音效验收不能证明能生成带歌词的完整歌曲。决策如下：

- [x] 只需要音效，确认可以放弃原来的歌曲能力。
- [ ] 仍需要歌曲，已用 ComfyUI 替代工作流生成代表性样本，验证语言与歌词、曲风、段落、时长、输出格式、显存和耗时，调用方已适配新输入。
- [ ] 仍需要歌曲，替代工作流尚未通过验收。保留 YuE2，暂不执行 D、E。

记录：2026-12-21 用户确认不再需要歌曲生成。保留 ComfyUI 音效能力，不提供歌曲替代管线，不迁移旧输入。

不要把 `yue2-song` 静默指向音效工作流。`style`、`lyrics`、`duration` 与 `prompt`、`seconds` 的含义不同。替代方案使用新管线名，调用方显式迁移。

## 5. D — 停止新单并处理存量（P1，保留双后端的过渡版本）

过渡版本：`1b36418`。如需独立构建，可执行 `git worktree add --detach ../mahoujin-drain 1b36418`，在该目录按原有构建流程生成 Server 和 Client。只启动一个 Server。清理旧任务之前保留旧 Client 和资源配置，否则排队任务可能失去可执行节点。

- [ ] 盘点所有 `provider=yue2` 的管线、节点、脚本和调用方，包括自定义名称。保留一条可下载的历史任务作为回归样本。备份配置、旧版构建、工作流、数据库及产物目录；SQLite 使用一致性备份，不要只复制运行中的 `.db` 而忽略 WAL。
- [x] 在过渡版本中关闭 YuE2 新单入口，保留原适配器处理已受理任务。按管线的 `provider` 判断，不按名称或 `kind=audio` 判断。新请求返回 `409 provider_retired`，不写入 `queued`。同一幂等键和相同请求仍返回原任务，参数冲突仍报 `409`。
- [x] 同时禁止新建 YuE2 管线及自动补建 `yue2-song`。处理存量前保留旧节点的必要管线关联、查询和取消能力，避免关掉自动注册后排队任务失去可执行节点。
- [ ] 已排队的任务由原后端完成，或经确认后取消；运行中的任务等待结束或确认远端取消。不要直接修改数据库任务状态，不要把旧输入自动重投到 ComfyUI。
- [ ] 确认无遗留作业后，移除 Client 配置中的 YuE2 资源并重启 Client。核实同机 ComfyUI 心跳、发现、派单正常。历史管线只读，保留旧任务、产物、幂等记录和主机锁。

**下线检查：** 可在一致性数据库快照中执行以下只读查询，不要只看 Web 最近一页。前两条应无结果；第三条逐项核实，不能因迁移自动解锁。最终切换前再确认真实节点已无 YuE2 作业。

```sql
SELECT id, pipeline_name, status, host_id, remote_job_id
FROM jobs WHERE provider = 'yue2' AND status IN ('queued', 'running');

SELECT id, host_id, enabled FROM nodes WHERE provider = 'yue2';

SELECT b.host_id, b.job_id, b.reason FROM host_blocks AS b
JOIN jobs AS j ON j.id = b.job_id WHERE j.provider = 'yue2';
```

## 6. E — 移除独立执行后端（P2）

新版 Server 在调度器恢复前检查数据库。如遇排队或运行中的 YuE2 任务，会打印任务 ID 和状态并停止启动，不修改该任务及资源注册。检查通过后移除旧节点注册，不删除管线、任务、产物、幂等记录或主机锁。新版 Client 仅接受 `provider = "comfyui"`，更新 Client 前应移除已下线的资源配置。

| 范围 | 修改入口与验收要求 |
|---|---|
| Server | `server/cmd/server/main.go`、`internal/provider/{provider,yue2}.go`、`internal/api/{yue2_default,monitor,discovery,validate}.go`：移除执行注册、特殊心跳和发现逻辑；保留历史数据解码及新单拒绝逻辑。为旧库升级保留有未完成任务时的检查，不能直接丢弃远端状态。 |
| Client / 契约 | `client/internal/config/`、`client/cmd/mahoujin-client/`、`contracts/`：清理默认项、示例和协议说明。旧 Client 同时上报两种资源时，Server 应忽略或停用 YuE2 并给出提示，不能使整次心跳及 ComfyUI 资源失效。 |
| Web | `web/src/views/PipelinesView.vue`、`components/NodeDetailsModal.vue`、`types/`、`utils/format.ts`：新建时去掉后端选择；历史记录保留可读标签，不显示为 ComfyUI。保留音频筛选、播放、下载及主机解锁确认。 |
| Skill / 部署 | `skills/mahoujin/`、`tools/yue2-node/`、`docs/deploy.md`、各级 README 和配置模板：替换调用示例、测试夹具和部署指引。回滚期保留旧安装包；不再分发时再清理打包工具。 |

- [ ] 在旧数据库副本上升级，确认旧任务详情、音频播放、鉴权下载和相同请求的幂等回放正常。历史管线不能被新单使用，也不能因旧 Client 重连而恢复接单。
- [ ] 在空数据库上启动，仅配置 ComfyUI，验证图片、3D、音频，验证同机串行、跨机并行。检查 `rg -ni 'yue2|yue-?server'` 的剩余引用，区分历史兼容与运行时依赖，不按关键字批量删除。

**回滚：** 若出现错误放行主机、任务丢失、旧产物不可读或新节点无法上线，暂停新提交，核实在途任务和远端队列，再回退到 D 的双后端过渡版本及对应 Client 配置。保持单 Server 运行。优先沿用兼容数据库；如必须恢复备份，先保存当前数据并核对备份后的任务、产物、幂等键和主机锁，避免重复执行。确认远端安全后再恢复派单。

## 7. F — 后续独立改进（不作为下线前提）

- [ ] **固定排队任务的工作流。** 当前 [创建任务](../server/internal/api/server.go) 只记录管线名等信息，[派单时](../server/internal/scheduler/scheduler.go) 再拿最新配置。先考虑在入队时保存不可变的工作流快照，后续再做版本去重。验收：A 入队后将工作流从 v1 改为 v2，重启后 A 仍执行 v1，新任务执行 v2。
- [ ] **多机共享逻辑管线。** [自动发现同步](../server/internal/store/discovery.go) 目前按来源节点和路径区分，同名可能带哈希后缀。短期在兼容节点显式声明同一管线名；长期按工作流内容、输入契约和模型依赖确认兼容后再关联。验收：两台兼容主机可接同名任务，同名但不兼容的工作流不会被合并。
- [ ] **管理工作流资产。** 将可复用模板、样例输入、模型与节点依赖说明逐步整理到 `workflows/<kind>/<name>/`。先从 `tools/sfx/` 试点，迁移时同步更新脚本、文档和本文的验收路径。参数表单和新产物类型另行评估。

## 8. 回归命令与验收记录

在仓库根目录运行，Web 依赖未安装时先在 `web/` 执行 `npm ci`。A、B 优先跑 Server 测试；准备切换后端前跑完整回归。

```powershell
go -C server test ./...
go -C client test ./...
npm --prefix web test
npm --prefix web run build
python skills/mahoujin/scripts/test_mahoujin.py
```

自动化测试使用模拟服务，不能代替真实 GPU 生成、远端取消确认或历史库升级演练。每次验收记录提交号和结果，不记录 token。

| 验收项 | 提交 / 任务 ID | 结果与遗留问题 |
|---|---|---|
| A 主机互斥与重启恢复 | `f56a4ac` | 模拟测试通过：同机等待、跨机派单、确认离队后放行、队列不可查时隔离、清理中 SQLite 快照恢复及取消超时。实际生成机取消仍待验证。 |
| B 音频 API 与 Web | `ce4b9c0` | 同一 Stable Audio 模板的手动创建、自动发现、描述编辑、模拟 Agent 生成与中心鉴权下载通过；验证 `sfx-test.mp3`、`audio/mpeg` 和文件内容。第 8 节全部回归命令及 `go -C server vet ./...` 通过（Web 21 项、Skill 6 项）。 |
| B 实机生成、播放、下载与编辑 | — | 当前环境未配置完整的中心连接参数，尚未提交实机任务。按第 3 节补验并记录任务及产物 ID。 |
| C 歌曲需求决策 | 2026-12-21 | 用户确认放弃原歌曲能力。 |
| D 停单、幂等与主机锁 | `1b36418` | 过渡版 Server 测试通过：旧管线重新关联但不自动补建、新单拒绝、历史幂等回放、参数冲突、鉴权下载及主机锁保留。未接触部署库，线上存量须按第 5 节核查。 |
| E 空库、模拟旧库和混合客户端 | `77048bb` | Server / Client 全量测试及 vet、Web 测试（22 项）与构建、Skill 测试（6 项）通过。旧 Client 混合心跳可继续发现并执行 ComfyUI 音效任务；历史记录只读。已检查剩余引用，仅用于迁移、兼容、测试和来源说明。 |
| E 升级及回滚演练 | `3234a55` → `1b36418` → `77048bb` | 临时数据库：用旧版提交排队任务，新版拒绝启动；过渡版经 API 取消该测试任务。随后升级、回退至过渡版、再次升级，均可查询与回放原任务，拒绝新单。真实环境的远端作业、旧产物播放和 GPU 验收仍待核实。 |
