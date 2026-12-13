<p align="center">
  <img src="docs/assets/hearth-banner.svg" width="100%" alt="Hearth — A quiet home for your game servers." />
</p>

<p align="center">
  <strong>简体中文</strong>&nbsp;&nbsp;|&nbsp;&nbsp;<a href="README.en.md">English</a>
</p>

<p align="center">
  面向小型自托管服务器的轻量游戏服控制台。<br />
  让朋友只用一个网址和密码，就能查看状态、更新版本或安全重启服务器。
</p>

<p align="center">
  <code>Go</code>&nbsp;&nbsp;·&nbsp;&nbsp;<code>Vue 3</code>&nbsp;&nbsp;·&nbsp;&nbsp;<code>Windows Server</code>&nbsp;&nbsp;·&nbsp;&nbsp;<code>Palworld 1.0</code>
</p>

---

![Hearth 控制台](docs/assets/dashboard.png)

## Hearth 是什么

Hearth 把前端和 API 合并为一个 Go 二进制，可以原地接管现有 SteamCMD 游戏安装，也可
在管理员明确确认后安装新的 Palworld 或 DST Dedicated Server。它不要求 Docker，不自动接管、
启动或迁移存档。当前生产适配器支持 Windows 帕鲁，以及现有 DST Dedicated Server 与 cluster
的接管、Master/Caves 生命周期、配置、版本检查、静止存档备份和安全更新。DST 新安装会原子
创建一个全新 cluster 并保持停服；DST 模组管理和面板内恢复仍不在当前范围。Palworld 官方模组
已支持有界清单、匿名详情确认、停服 ZIP 安装与更新、现有目录接管、带完整备份的停服启用/停用及
可恢复的隔离移除。

适合这样的场景：

- 只有几位固定朋友，不需要复杂的托管平台。
- 游戏已经安装并拥有现有存档，或希望从空白 Windows 服务器开始受控安装。
- 希望朋友能自行更新、重启或备份，不再等待服主远程操作。
- 需要清楚的权限边界，但不想引入数据库和账号系统。

## 能力

| 范围 | 当前实现 |
| --- | --- |
| 游戏生命周期 | 启动、安全停止、重启、SteamCMD 更新、ZIP 备份和阶段进度 |
| 帕鲁配置 | 分源读取和增量保存 `WorldOption.sav` / `PalWorldSettings.ini`，显示重复项冲突 |
| 帕鲁官方模组 | Workshop 清单与详情确认、停服安装、显式接管、备份后更新或启停、可选启动验证及可恢复隔离移除；不自动下载依赖 |
| 状态监控 | CPU、内存、磁盘、进程、版本、低频检查 Palworld public 分支、存档 ID、在线人数与昵称和运行时间 |
| 访问控制 | 一个管理员密码、最多 20 个无用户名成员密码、权限模板、渐进限流与 IP 黑白名单 |
| 审计 | 管理员可查看最近任务活动、任务日志、登录/攻击、安全操作和参数审计；不记录密码明文 |
| 部署 | Windows 程序、零游戏首次向导、只读探测/显式接管、管理员触发安装、计划任务自启动与安全自更新 |

### 权限模型

| 操作 | 管理员 | 成员密码 |
| --- | :---: | :---: |
| 查看状态 | ✓ | 始终允许 |
| 启动、停止、重启 | ✓ | 可勾选 |
| 更新服务端 | ✓ | 可勾选 |
| 创建存档备份 | ✓ | 可勾选 |
| 修改帕鲁日常玩法参数 | ✓ | 可勾选 |
| 修改系统/安全参数与 `WorldOption.sav` | ✓ | — |
| 管理成员密码 | ✓ | — |
| 查看任务日志、IP 黑白名单与三类审计 | ✓ | — |

新成员默认只读。管理员可选“只读、日常管理、服主管理”模板，再调整具体勾选项。
成员密码使用随机盐和 PBKDF2-SHA256 摘要保存；前端按权限隐藏或禁用入口，后端仍会
独立校验每次请求。删除成员或修改其密码、权限时，该成员现有会话会立即失效。
管理员与新建/修改的成员密码最低为 10 个字符；这是最低可用限制，仍建议使用 14 个
字符以上的唯一密码或长短语。

“修改帕鲁玩法参数”使用服务端白名单，只开放服务器名称/描述/人数、时间与经验倍率、
捕获与采集倍率、难度、死亡惩罚、随机化、语音、快速传送、玩家列表和禁用科技列表。
密码、REST/RCON、跨平台、模组、性能/磁盘参数、未知高级参数及完整
`WorldOption.sav` 始终只允许管理员操作。旧版 `palworld.settings` 成员权限升级后会
自动收敛为这项玩法权限，不会继续保留过宽访问。

主页“最近活动”和完整任务日志保持管理员专属。成员不会看到历史活动列表，但仍会在
总览和游戏详情页看到其有权发起的当前任务阶段与进度。任务历史使用位于 Hearth 状态目录的
轻量索引跨面板重启保留，默认保留最近 100 条且最长 30 天；记录到期时同步删除其关联的
Hearth 任务日志。面板日志常驻任务日志页；每次启动、更新或版本检查生成的日志与对应操作
记录关联，点击时才读取，运行中的任务会自动显示且任务标签可以关闭。当前选中的日志会在
日志页快速刷新，游戏启动任务完成后仍可继续跟随其控制台输出。

每次成功保存 `PalWorldSettings.ini` 后，后端会根据保存前后的结构化结果计算真实变化，
记录时间、操作者、来源 IP、配置版本和参数前后值。敏感参数只记录“已修改”，不写入值。
记录保存在 `config-audit.jsonl`，达到 5 MiB 后轮转并保留一代；管理员可在“访问权限 →
参数审计”查看最近 1000 条。`WorldOption.sav` 目前保持管理员专属，但不做逐参数审计。
登录审计文件同样在 5 MiB 时轮转。成员凭据、IP 规则、游戏接管/安装任务启动和后台设置的成功变更进入独立的
`operation-audit.jsonl`：明确区分操作者来源 IP 与成员编号或目标 IP，不记录密码及摘要，
保留最近 1000 条并采用相同的 5 MiB 单代轮转策略。

登录保护采用按来源自适应退避：普通来源连续失败 5 次后从 1 秒开始逐步延长，最长
5 分钟；已签名的可信设备和 IP 白名单使用独立的保留校验通道与更宽阈值，避免外部攻击
完全占满正常用户的密码校验能力。这里的“可信”只影响限流，不是免密登录：页面仍会要求
输入管理员或成员密码，设备 Cookie 本身不能访问任何已认证 API。密码摘要校验的并发数
也有固定上限，避免 PBKDF2 被大量并发请求拖垮。

达到攻击阈值后，登录审计会明确标记“疑似自动化登录尝试”或“疑似暴力破解”。管理员
可以在登录记录右侧三点菜单将该次登录来源 IP 快速加入黑名单 24 小时或白名单 7 天，也可以在
“IP 黑白名单”页设置 1 小时至 365 天或永久规则。黑名单在密码计算前拒绝请求；白名单
仍必须输入正确密码。规则与成员凭据变更只进入“安全操作审计”，不会伪装成登录记录。

Hearth 只接受来自 `trustedProxyCidrs` 中代理的 `X-Forwarded-For` 和
`X-Forwarded-Proto`，并从代理链右侧解析真实客户端地址。默认只信任本机回环地址，
适合反向代理与 Hearth 同机部署。若代理在另一台机器上，应只加入该代理的固定地址或
最小 CIDR，不能写成 `0.0.0.0/0`；否则客户端可能伪造来源 IP 和 HTTPS 标记。

## Windows 快速安装

要求：

- Windows Server 2022 或兼容版本
- SteamCMD 和 Palworld Dedicated Server 可选；没有游戏时可先只安装 Hearth
- 管理员 PowerShell

构建安装包：

```bash
make windows-package
```

解压生成的 `hearth-windows-amd64-v<版本号>.zip`，确保这些文件位于同一目录：

```text
hearth.exe
hearth-updater.exe
install-windows.ps1
uninstall-windows.ps1
LICENSE
VERSION
THIRD_PARTY_NOTICES.md
THIRD_PARTY_NOTICES.zh-CN.md
```

在管理员 PowerShell 中运行：

```powershell
Set-ExecutionPolicy -Scope Process Bypass
.\install-windows.ps1
```

安装器输入的是 Hearth 管理员密码，与帕鲁的 `AdminPassword` 相互独立。安装器只安装
Hearth 和启动任务，不会停止、启动、更新或修改正在运行的 Palworld。启动时的探测仅
检查受限目录和文件元数据，不下载或接管游戏。

## 第一次配置游戏

1. 安装 Hearth，在 ECS 内打开 `http://127.0.0.1:8080`。
2. 没有任何游戏时，管理员主页显示首次启动向导；已有至少一个游戏后，从独立的
   “系统设置 → 游戏管理”进入。
3. 现有 Palworld 请先正常保存并关闭，再选择探测结果并明确确认接管；新服务器只选择
   SteamCMD 根目录，Palworld 固定安装到其标准 `steamapps\\common\\PalServer` 目录。
   管理员确认后才开始联网安装，完成后不会自动启动。
4. 新建 DST 时还要明确选择一个尚不存在的 cluster 目录和服务器名，可选填写 Klei Token；
   Hearth 会创建 Master/Caves 基础配置并接管，但不会启动。已有 DST 存档始终使用探测与接管。
5. 从 Hearth 启动服务器；启动本身不依赖 REST API。DST 未配置 Token 时会保持不可启动。
6. 如果需要 Palworld 玩家数据以及运行中的安全停止、重启、更新和备份，再进入 INI 配置来源，
   设置非空 `AdminPassword`、启用 `RESTAPIEnabled` 并确认 `RESTAPIPort=8212`。

Hearth 固定从 `127.0.0.1` 访问 Palworld REST API。REST 不可用时仍允许启动，
停止和重启会在明确提示存档风险并再次确认后，先尝试安全关闭，再回退为终止当前识别到的
Palworld 进程。运行中的更新和备份仍要求 REST API，绝不会自动退化为强制结束进程。

详情页在线玩家列表只展示经过清理的游戏昵称，不通过面板 API 返回平台账号、Player ID
或 User ID。玩家上限优先取运行中 REST metrics 的实际值；REST 不可用且当前世界存在
`WorldOption.sav` 时显示“上限未知”，不会错误使用可能已被 WorldOption 接管的 INI 值。
安全关闭前会再次查询在线人数：确认无人在线时把通知等待缩短到 5 秒；有人在线或无法
确认人数时仍使用 `shutdownWaitSeconds`（默认 30 秒），任务详情会显示关闭倒计时。

成功创建 ZIP 后，Hearth 会清理自身命名的旧备份：默认删除超过 30 天的文件，并从最旧
文件开始继续清理，直到这些备份合计不超过 20 GiB。刚创建成功的备份始终保留；手工命名
或其他程序生成的文件不在清理范围内。阈值可通过 `backupRetentionDays` 和
`backupMaxTotalGB` 调整。

完整流程见 [Windows 帕鲁部署指南](docs/windows-palworld.md) 和
[Windows DST 部署指南](docs/windows-dst.md)。

面板自身更新的校验、健康检查和回滚说明见
[面板安全更新指南](docs/panel-update.md)。

三个已确认的开源迭代边界见 [Hearth 路线图](ROADMAP.md)。

## 检查 Palworld 新版本

Palworld 详情页在“当前版本”旁显示服务端版本检查状态。Hearth 启动 30 秒后尝试首次
检查，之后每 15 分钟判断一次；距离最近一次成功检查满 6 小时才会再次执行。也可以点击
“检查新版本”立即触发。失败自动重试至少间隔 1 小时。检查仍是普通串行任务，不会抢占
其他 Hearth 或 SteamCMD 任务。

检查分为两个内部阶段：先让 SteamCMD 完成自身准备，再单独刷新 App ID `2394010` 的
public 分支信息。SteamCMD 自身版本既不展示，也不参与服务端更新结论；页面只显示
Palworld 服务端是否有可用更新。手动检查需要“更新服务端”权限。结果只缓存在当前 Hearth
进程中，面板重启或本机服务端 Build ID 变化后重新检查。更新结论比较本机已安装 depot
manifest 与 public 分支对应 depot manifest，而不是 App 顶层 Build ID，因此不会把只影响
其他 depot 或应用元数据的变化误报为 Palworld 服务端更新，且不依赖第三方版本站点。

正式更新时，SteamCMD 启动阶段会先检查并按需更新自身。Hearth 把日志持续增长视为进展，
所以自身更新、下载和校验不会触发误超时；默认连续 30 分钟没有任何日志进展才终止
SteamCMD 进程树并提示重试。若 SteamCMD 在自更新后正常退出但还没有确认 Palworld 更新
完成，Hearth 会自动重试一次，并且只有看到 App ID `2394010` 的成功标志才会宣布完成。
若标志明确为 `already up to date`，任务会显示“服务器已是最新版”并清除旧更新提示。

DST 使用同一套公共 depot manifest 解析，但固定查询 Dedicated Server App `343050`。运行中的
DST 没有 REST 保存和安全关闭通道：单独备份必须先手动停止 Master/Caves；安全更新则在管理员
明确确认风险后停止两个分片，对静止 cluster 创建 ZIP，再执行 SteamCMD 更新并按任务前状态恢复。
更新失败仍保留新备份并尝试恢复原运行状态。备份保留天数、容量上限和 SteamCMD 无进展超时
对两个游戏同时生效；Hearth 不自动处理 DST 模组，也不把 SteamCMD 自身版本显示为游戏版本。

## 本地开发

要求 Go 1.26.5+、Node.js 22+ 和 pnpm 10+。

```bash
pnpm --dir web install
make dev-api
make dev-web
```

演示环境地址为 `http://127.0.0.1:5173`，密码为 `admin`。

生产构建：

```bash
make build
```

产物位于 `bin/hearth`。本地演示也可以直接运行：

```bash
HEARTH_DEMO=true HEARTH_ADMIN_PASSWORD='replace-me' ./bin/hearth
```

## 项目边界

- 当前生产适配器支持 Windows Palworld 1.0，以及 Windows DST Dedicated Server/cluster 的
  管理员确认安装或现有实例接管。
- 不执行来自前端的任意 Shell 文本。
- 同一游戏同时只运行一个变更任务。
- 只为已接管游戏的低频版本检查启动 SteamCMD；繁忙或已有 SteamCMD 时自动跳过。
- 不长期保存监控时间序列或版本检查结果。
- 运行中的世界规则可以查看和编辑，但必须安全停服后才能写入。
- 不明确识别存档时拒绝猜测，不绑定固定世界 ID。

## 文档

- [Windows 帕鲁部署与升级](docs/windows-palworld.md)
- [Windows DST 部署与升级](docs/windows-dst.md)
- [面板安全更新](docs/panel-update.md)
- [架构与安全边界](docs/architecture.md)
- [1.1.0–1.4.x 路线图](ROADMAP.md)
- [参与贡献](CONTRIBUTING.md)
- [安全报告策略](SECURITY.md)
- [MIT 开源许可证](LICENSE)
- [版本变更记录](CHANGELOG.md)
- [第三方组件声明](THIRD_PARTY_NOTICES.zh-CN.md)

公网入口属于部署层能力，不由 Hearth 配置或维护。如需让朋友访问，推荐在面板外使用
Tailscale Funnel 等 HTTPS 入口；不要直接向公网开放 Hearth 的 8080 或 Palworld REST
API 的 8212 端口。
