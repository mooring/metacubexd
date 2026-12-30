# mxserver — 你自己的 MetaCubeXD 风格服务器，Go 实现

[English](README.md)

一个 Go 单二进制，在 Windows、macOS 和 Linux 上提供“MetaCubeXD
server”功能集，无需 TypeScript 工程：

- 以子进程（sidecar）方式监管官方 **mihomo** 二进制
- 托管**预构建的 MetaCubeXD Web UI**（静态文件，无 TS 工具链）
- 补上 mihomo API 没有的控制层：
  - **profile 存储** — 创建 / 上传 / 删除命名 profile
  - **profile 切换** — 激活 = 渲染配置、用 `mihomo -t` 校验、
    热重载运行中的内核（失败则重启），配置无效时回滚
  - **订阅导入**（URL 抓取，`clash.meta` UA）
  - **追加规则** — 每 profile 的覆盖规则以纯文本存储，激活时
    前置，订阅刷新后仍保留；追加到当前 profile 会自动重新激活
  - **全局规则扩展（Extend）** — Clash Verge 风格的
    prepend/append/delete 列表，对每个 profile 生效，在仪表盘
    Extend 页面编辑
  - **全局配置覆盖** — 配置页设置在渲染时覆盖每个 profile，
    重载/重启后仍保留
  - **关键词 + 协议自动切换** — 每组自动选节点，范围精确等于
    仪表盘过滤出的子集
  - **内核版本管理** — 在仪表盘按平台下载/切换 mihomo 版本。
    官方 linux/darwin amd64 包要求 x86-64-v3（AVX2/FMA），老 CPU 上
    切换会被直接拒绝并说明原因；这类机器请手动放一份
    `mihomo-linux-amd64-compatible-<版本>.gz` 解压出的二进制
  - **UI 原地更新** — fork UI 包来自 GitHub Releases，运行中替换
    （见下方“更新”）

浏览器仍通过 mihomo 自己的 API（`external-controller`）做节点选择、
连接、实时规则和日志——那是仪表盘的本职，它已经做得很好。

## 目录结构

```
mxserver/
  main.go            仅入口 — 实现在 src/ 下
  src/               每模块一个包（stdlib + gopkg.in/yaml.v3）：
    server/            HTTP API、路由、激活编排、入口
    kernel/            mihomo sidecar 监管（含 root-helper 模式）
    kernelver/         内核版本列表 / 下载 / 切换
    profiles/          profile 存储 + 订阅导入
    render/            配置组合（extend + overrides + autoswitch + defaults）
    extend/            全局 extend 存储（prepend / append / delete）
    overrides/         全局配置覆盖存储
    autoswitch/        每组关键词/协议自动切换
    geosite/           geosite.dat 解析 + 搜索
    rootkernel/        root 内核 helper 检测 + sudoers 规格
    uiupdate/          从 GitHub Releases 原地更新 UI 包
    util/              YAML 节点辅助、JSON/日志管道
  mxserver-bin       编译好的 linux/amd64 二进制（重建：go build -ldflags "-s -w" -buildvcs=false -trimpath -o mxserver-bin .）
  bin/mihomo         mihomo v1.19.34 linux/amd64（按你的架构/版本替换）
  ui/                预构建 MetaCubeXD（gh-pages 构建）
  profiles/          你的 profile 存储（git 中为空；profile 永不提交）
  data/              运行时创建：config.yaml、active.txt、mihomo.log、geo 缓存
  mxserver.service   systemd unit（已安装布局，见下）
  mxserver.openrc    Alpine 的 OpenRC init 脚本（同一布局）
  installer/         Windows setup.exe（NSIS 脚本 + build-setup.sh）
```

## 运行

```sh
cd mxserver
CONTROL_TOKEN=<token> CLASH_SECRET=<secret> MX_ADDR=:8081 \
  ./mxserver-bin -mihomo ./bin/mihomo
```

- UI + 控制 API：`http://<host>:8081/`
- 在仪表盘连接表单中指向 `http://<host>:9090`，密钥填
  `CLASH_SECRET`。mxserver 会把该密钥（和控制器地址）注入每个
  激活的配置，覆盖 profile 文件本身的写法。
- 环境里没设 token 时，mxserver 会生成并在启动日志中打印一次。
- 尚无激活 profile 时内核也会启动——用仅 API 的 bootstrap 配置
  （无代理端口、无 TUN、无规则）——这样全新安装时仪表盘也能连接
  登录；导入并激活 profile 后内核即在其上运行。
- 配置页设置（模式、端口、DNS、sniffer、TUN……）是全局的，不按
  订阅区分：存放在 `data/config-overrides.yaml`，渲染时覆盖每个
  profile，因此 profile 切换、订阅刷新、配置重载、内核重启都
  不会丢。配置页编辑永不修改存储的 profile 文件。
- 首次激活会把 GeoIP 数据库下载到 `data/`（内核自己做）；网络
  受限时可手动放入 `geoip.metadb`。

参数：`-addr :8080`、`-data ./data`、`-profiles ./profiles`、
`-ui ./ui`、`-mihomo <path>`、`-api-addr 127.0.0.1:9090`、
`-validate=true`、`-autostart=true`、`-env <path>`。每个参数都有
环境变量对应（`MX_ADDR`、`MX_DATA`、`MX_PROFILES`、`MX_UI`、
`MIHOMO_BIN`、`CLASH_API_ADDR`、`MX_ENV_FILE`）。内核 API 默认只监听
本机回环地址；mxserver 会在同源路径 `/api/kernel` 反向代理它
（HTTP + WebSocket，仍需内核 secret），`config.js` 也会把面板默认
后端指向那里，所以只需要对外开放 UI 端口。只有当浏览器必须直连
9090 时，才在 `mxserver.env` 里设置 `CLASH_API_ADDR=0.0.0.0:9090`。

env 文件（`mxserver.env`：`MX_ADDR`、`CONTROL_TOKEN`、
`CLASH_SECRET`；LF 或 CRLF 都能解析）搜索顺序：先
`-env`/`MX_ENV_FILE` 路径，再可执行文件旁，再 Windows 按用户根
目录，再 `-data` 目录的父目录；mxserver 会记录加载了哪个文件，
找不到时大声警告（token 只为本次运行生成）。文件值**覆盖继承的
环境变量**——Windows 机器/用户环境里残留的旧 `CLASH_SECRET`
无法遮蔽 env 文件。Windows 服务注册时带显式 `-env` 路径，因为
以 LocalSystem 运行时按用户解析与安装用户不同。编辑 env 文件
无需重启服务：每次内核（重）启动渲染和每次 profile 激活都会
先重读它，所以在仪表盘重启核心即可应用新密钥/token。而且 env
密钥永远压过过期的渲染配置：每条渲染路径（成功、profile 损坏、
bootstrap）在内核启动前都会把 `config.yaml` 的
`secret:`/`external-controller:` 强制同步为 env 值，用 env 密钥
登录仪表盘永远可用。Linux/macOS 上 env 文件位于
`/var/lib/mihomo-server/mxserver.env`；Windows 上位于
`%AppData%\mxserver\mxserver.env`。

## 控制 API

除 health 外，所有端点都需要 `Authorization: Bearer <CONTROL_TOKEN>`。

| 方法    | 路径                                       | Body / 说明                                   |
| ------- | ------------------------------------------ | --------------------------------------------- |
| GET     | `/api/control/health`                      | 无需鉴权                                      |
| GET     | `/api/control/status`                      | 内核 pid、当前 profile                        |
| GET     | `/api/control/profiles`                    | 列表                                          |
| PUT     | `/api/control/profiles/{name}`             | 原始 YAML body；原样存储                      |
| DELETE  | `/api/control/profiles/{name}`             | 拒绝删除当前 profile                          |
| POST    | `/api/control/profiles/import-url`         | `{"name": "...", "url": "https://..."}`       |
| POST    | `/api/control/profiles/{name}/activate`    | 校验 + 热重载                                 |
| GET     | `/api/control/profiles/{name}/rules`       | 当前覆盖规则                                  |
| PUT     | `/api/control/profiles/{name}/rules`       | `{"rules": ["...", "..."]}` 全部替换          |
| POST    | `/api/control/profiles/{name}/rules`       | `{"rule": "DOMAIN-SUFFIX,x.com,DIRECT"}` 追加 |
| POST    | `/api/control/kernel/start\|stop\|restart` |                                               |
| GET/PUT | `/api/control/extend`                      | 全局 prepend/append/delete 规则列表           |
| GET/PUT | `/api/control/autoswitch`                  | 每组关键词/协议自动切换                       |
| GET     | `/api/control/kernel/versions`             | 内置 + 已管理 + 近期稳定标签                  |
| POST    | `/api/control/kernel/switch`               | `{"version": "vX.Y.Z"}` 下载 + 切换           |
| POST    | `/api/control/geo/update`                  | 刷新 geo 数据文件                             |
| GET     | `/api/control/geosite/search?domain=`      | 匹配域名的 GeoSite 分类                       |
| GET     | `/api/control/geosite/names?q=`            | GeoSite 分类名搜索                            |
| GET     | `/api/control/geosite/domains?name=&page=` | 分类的域名分页                                |
| GET     | `/api/control/ui/update-check`             | 当前 vs 最新 fork UI 包                       |
| POST    | `/api/control/ui/update`                   | 下载 + 校验 + 原地替换 UI 包                  |

对**当前** profile 追加/替换规则会重新激活它，变更一秒内在内核
生效（已验证：规则出现在 mihomo 的 `GET /rules` 中）。

## 仪表盘管理 UI

mxserver 同时实现仪表盘自己的 agent 契约，所以自带 MetaCubeXD UI
从 mxserver 提供时自带 **Profiles** 和 **Control** 页面——无需
单独 agent：

- `GET /config.js` 动态提供并带控制 token，能打开仪表盘的人
  自动解锁管理 UI（一体化模型）。token 仍把守每个 API 调用。
- `GET /api/control/info` 报告 mxserver 实现的功能：
  `profiles`、`kernel-control`、`logs-sse`、`kernel-version`、
  `geo-assets`、`geosite-search`、`runtime-config`、`tun`、
  `config-sections`、`config-overrides`、`extend`、`autoswitch`、
  `ui-update`，以及——macOS 和 Linux 上——`root-kernel`。
  未实现的功能（系统代理、WebDAV 备份、可视化配置编辑器）在 UI
  中保持隐藏。
- 渲染时默认值：每个渲染配置在 profile 未设置该键时获得
  `allow-lan: true`、`unified-delay: true` 和 TUN 区块
  （`enable: true`、`stack: mixed`，区块新建时加 `auto-route` /
  `auto-detect-interface`）。profile 显式设置的值永远优先——TUN
  开关存下的 `tun.enable: false` 保持关闭。
- 全局规则扩展（Clash Verge 风格）：`GET/PUT
/api/control/extend` 管理 `<data>/extend.yaml`
  （`{prepend, append, delete}`），渲染每个 profile 时应用——先
  prepend 规则，再 profile 的每-profile 覆盖规则，再 profile
  自有规则（去掉与 delete 列表完全匹配的），最后 append 规则。
  保存会重新应用当前 profile。仪表盘新增 **Extend** 页面
  （侧边栏）：Clash Verge 风格结构化编辑器，Prepend/Append/Delete
  标签页（增/改/重排，策略建议来自当前 profile 且保留自由文本），
  全部 37 种 mihomo 规则类型在可搜索选择器中带一行定义，另有可
  折叠参考表；逻辑规则结构化解析（AND/OR/NOT/SUB-RULE；无法
  解析的行保持原始并逐字保留）；每列表搜索、分页、列排序
  （MATCH 行置底）、新规则插入首位、Advanced 原始文本模式带复制
  按钮，以及按域名或分类名搜索 `geosite.dat` 并分页列出分类
  域名（类型/域名/属性）的 Geo 对话框。
- 每组关键词自动切换：`GET/PUT /api/control/autoswitch` 管理
  `<data>/autoswitch.yaml`（`{groups: {<name>: {keyword,
enabled, protocols}}}`）。keyword 是代理页该组查找框文本
  （不区分大小写子串，`|` 分隔备选）；`protocols` 是该组漏斗
  弹窗的协议过滤 token（`udp|xudp|tfo`、`type:<小写类型>`）。
  启用后该组渲染为 `url-test` 组，成员仅限同时匹配两者的节点
  （容差 100 ms、间隔 180 s、超时 5 s、3 次失败摘除）——内核的
  自动选择就在仪表盘关键词 + 协议过滤显示的同一子集内运行。
  协议事实在渲染时从 profile 解析，与内核报告值一致（udp：显式
  标志，hysteria/hysteria2/tuic 恒真，http/wireguard 恒假；
  xudp：packet-encoding 选择——vless 除非 `packetaddr` 否则真，
  vmess 仅 `packet-encoding: xudp` 时真，其余假；组成员只向上
  汇总 udp）。协议范围适用于显式成员列表的组；provider 供数的
  组只做关键词范围（mihomo 组 `filter` 基于名字）。本已是自动
  型的组保留自己的健康检查调优，只限制成员；匹配为空则组不
  动。存储的 profile 永不修改。代理页在每组查找框旁显示开关，
  组头下显示关键词覆盖条（匹配/总数）；组有自动切换条目时，
  其协议弹窗编辑会同步到 agent（防抖）并重新渲染该组。
- 代理页（fork UI）：UDP 与 XUDP 在每个列表/卡片/表格/提示中
  分开显示——永不合并。协议过滤有全局（配置页）和每组（只列该组
  实际存在的协议的漏斗弹窗）；Jump to current / Switch to
  Recommended / Restore 作用于过滤后列表。表格模式点击表头
  排序。配置页还有全局字号设置（0.7–2.0 rem，文本与容器一起
  缩放）；UI 提供八种语言。
- 仪表盘配置编辑会保存，不只是热应用：
  `GET/PUT /api/control/config/section` 读写当前 profile 的一个
  顶层区块（map 值像 mihomo PATCH 一样合并，部分保存不会丢
  兄弟字段；`value: null` 删除该键）。配置页 PATCH 后持久化
  流程发送 `restart: false`（变更已生效）；普通 PUT 以一次内核
  重启重新激活 profile。保存的区块在每次内核启动时重新渲染进
  运行配置，重启即恢复。
- 内核监管不假报成功：`Start` 等待内核真正回答 API，否则带
  内核日志尾部失败（如端口被占）。启动时，前一个 mxserver 被
  无关闭钩子杀死（SIGKILL/OOM）遗留的孤儿 mihomo，会因其以
  我们的密钥应答而被识别并杀掉，仪表盘不会在显示另一 profile
  激活时读到过期内核的代理。密钥不同的监听者是外来 mihomo——
  不动，并记录警告。`GET/POST /api/control/tun` 对 TUN 开关
  同理——把 `tun:` 区块写入当前 profile 并重启内核（mxserver
  无特权 helper；内核以服务器自身权限运行）。
- UI 形态的 profile：`GET/POST /api/control/profiles`、
  `GET/PUT/DELETE /api/control/profiles/{id}`（PUT 接受 JSON
  更新；原始 YAML body 仍可用）、`POST
/api/control/profiles/import`（`{"url": "...", "name": "..."}`
  ——name 可选）、`.../{id}/duplicate|refresh|refresh-and-activate|validate|activate`。
  导入的订阅把 URL 记在 `<name>.meta.json` sidecar 中，支撑
  刷新和订阅用量卡片。
- UI 形态的内核：`GET /api/control/kernel/status`、
  `POST /api/control/kernel/start|stop|restart|rollback|recover`
  （rollback 恢复上次激活留下的 `config.yaml.bak`；recover 重置
  为最小仅直连配置）、`GET /api/control/kernel/logs`（内核日志
  SSE 流；接受 `?token=`，因 EventSource 不能带 header）。
- `POST /api/control/geo/update` 刷新 geo 数据文件；
  `GET /api/control/config/runtime` 以 YAML 返回运行配置。
- UI 更新：`GET /api/control/ui/update-check` 把当前包的
  `ui-version.txt` 与 fork 最新稳定 `ui-v*` GitHub Release
  比较；`POST /api/control/ui/update` 下载该 release 的
  `ui.zip`，用 release 的 `version.json` 校验 sha256，运行中
  替换进 UI 目录（旧包保留为 `ui.bak`）。来源覆盖：
  `MX_UI_RELEASES_URL`（Releases API 列表 URL）、
  `MX_UI_UPDATE_URL`（裸 `version.json` manifest URL，绕过
  Releases API）。
- 内核版本：`GET /api/control/kernel/versions` 列出内置内核、
  已管理下载和近期稳定 release 标签（GitHub API，缓存 30
  分钟）；`POST /api/control/kernel/switch`
  （`{"version": "vX.Y.Z"}`）按需下载该 release（GitHub 直连，
  公共镜像前缀兜底；安装前校验二进制报告的版本一致），替换并
  重启内核。已管理内核在 `<data>/kernels/`；选择持久化在
  `<data>/kernel.txt` 并在启动时重新应用。切回内置版本无需
  下载。

## 安装（系统级）

### Homebrew（macOS，tap 安装）

```sh
brew tap mooring/tap
brew install mxserver
brew services start mxserver
```

tap 里的 formula 会按你的架构（arm64/amd64）安装发布版二进制 +
仪表盘 UI，并把 mxserver 注册为 launchd 服务。升级用
`brew upgrade mxserver`，状态数据和 `mxserver.env` 在升级时保留。
仪表盘：<http://127.0.0.1:8081>（用 env 文件里的 `CONTROL_TOKEN`
登录，内核密钥是同一文件里的 `CLASH_SECRET`）。

Windows/Linux/macOS/FreeBSD（amd64 + arm64）的预编译包和 Windows
`setup.exe` 在 [GitHub Releases](https://github.com/mooring/metacubexd/releases)
页面（`mxserver-v*`）。

### 从源码安装

在仓库根目录，Linux 以 root 运行——macOS 以登录用户运行
（目标只对需要的步骤 sudo）：

```sh
make install          # Bun workspace 依赖（仅全新克隆）
make install-server   # 构建 + 安装 mxserver
```

`make install-server` 安装：

- 二进制：`/usr/local/bin/mxserver` 和 `/usr/local/bin/mihomo`
- 状态在 `/var/lib/mihomo-server/` 下：`ui/`（从本树构建的
  仪表盘）、`data/`（预置 `geoip.metadb` + `geosite.dat`）、
  `profiles/`，以及 `mxserver.env`——随机生成 `CONTROL_TOKEN` /
  `CLASH_SECRET` 和 `MX_ADDR=:8081`，模式 600，重装不覆盖。
  其中的 `CLASH_SECRET` 就是仪表盘密码。
- 按检测平台的 init 服务：systemd
  （`/etc/systemd/system/mxserver.service`）、Alpine 上 OpenRC
  （`/etc/init.d/mxserver`），或 macOS launchd——按用户
  LaunchAgent（`~/Library/LaunchAgents/com.metacubexd.mxserver.plist`，
  由本目录 `mxserver.plist` 渲染，路径和 `mxserver.env` 的 token
  烘焙其中，模式 600）。

macOS 上 `make install-server` 会在替换已安装文件前自动停止并卸载
已有 LaunchAgent，安装完成后加载新服务，无需手动执行 launchctl。
设置 `DESTDIR` 时仅暂存文件，不操作系统服务。

Linux 上安装后启用：

```sh
# systemd
sudo systemctl enable --now mxserver
# Alpine / OpenRC
sudo rc-update add mxserver default && sudo rc-service mxserver start
```

macOS 上以登录用户运行 `make install-server`（不要整体 sudo）：
它只用 sudo 把二进制装进 `/usr/local/bin` 并创建
`/var/lib/mihomo-server`，随后 chown 给你的用户，agent 和状态
目录下的一切都是你的。agent 无特权运行——仪表盘、API 和代理
端口可用，但 mihomo 的 TUN 设备需要 root。

mxserver 无特权时 TUN 靠 **root 内核模式**（配置页 → TUN 区块 →
“Run Kernel as Root” → [how to]）。mxserver 本身保持无特权、
永不持有你的密码；内核通过一个固定路径 helper 以 root 启动
（root 所有、仅 start/stop/status、每个路径都是固定常量——macOS
`/Library/PrivilegedHelperTools/mxserver-kernel-helper`，Linux
`/usr/local/libexec/mxserver-kernel-helper`），由
`/etc/sudoers.d/mxserver` 中恰好一行授权：

```
<user> ALL=(root) NOPASSWD: <helper> start, <helper> stop, <helper> status
```

精确路径、精确命令、无通配符、无其他。`make install-server`
安装两个文件（sudoers 文件先经 visudo 校验）；配置页 how-to
对话框收集实时 mxserver/mihomo/data 路径、由此生成同一行、在
日志风格区域显示一次性安装命令（带复制按钮），并列出服务器
检测结果（helper 文件、授权探针、模式、内核状态）与重新检测
按钮。`GET/POST /api/control/kernel/root-helper` 报告并切换
模式；选择持久化在 `<data>/kernel-root.txt`，内核以新模式
重启。Root 模式永远运行 `/usr/local/bin/mihomo` + 标准 data
目录——拒绝已管理内核下载或自定义路径，而不是悄悄运行别的。
Linux 系统服务本就以 root 运行，所以该模式对用户级
（`systemd --user`）安装有意义，同一 helper 和脚本原样可用。

路径可覆盖：`make install-server PREFIX=/usr
STATE_DIR=/srv/mxserver`，`DESTDIR=<dir>` 暂存整个布局（含平台
服务文件）而不碰 init 系统。`make uninstall-server` 移除二进制、
UI 和服务文件，但保留 `data/`、`profiles/` 和 `mxserver.env`。

## systemd / OpenRC / launchd

unit 文件（`mxserver.service`、`mxserver.openrc`、
`mxserver.plist`）假设上述已安装布局：二进制在
`/usr/local/bin`，状态在 `/var/lib/mihomo-server`，token 在
`/var/lib/mihomo-server/mxserver.env`（模式 600）。要从 checkout
手工运行服务，复制 unit、调整路径，把 `EnvironmentFile` / env
来源指向你自己的 env 文件。

macOS 上服务是 LaunchAgent，在你自己的 gui 域用 launchctl 控制
（plist label 为 `com.metacubexd.mxserver`）：
`bootstrap gui/$(id -u) <plist>` 启动，
`kickstart -k gui/$(id -u)/com.metacubexd.mxserver` 重启，
`bootout gui/$(id -u)/com.metacubexd.mxserver` 停止并卸载。
`make uninstall-server` 在删 plist 前先 bootout agent。
`make install-server` 同样在替换文件前 bootout 已有 agent，安装后
bootstrap 新 plist。plist 每次安装都从 `mxserver.env` 重新渲染，
所以 env 文件改 token 后重装即生效，无需另外 kickstart。

## Windows

`installer/build-setup.sh` 生成 `mxserver-setup.exe`（需要 Go、
curl、python3 和 NSIS 3 `makensis`）：一个安装包打包
`mxserver.exe`、`mihomo.exe` + `wintun.dll`（TUN 用）和 UI。

安装器默认把二进制和 UI 装到 `%ProgramFiles%\mxserver\`
（`mxserver.exe`、`mihomo.exe`、`wintun.dll`、`ui\`）；状态
始终按用户存放在 `%AppData%\mxserver\`（`data\`、`profiles\`，
以及随机 token、`:8081` 的 `mxserver.env`，生成一次、升级
保留），与安装目录无关，升级会记住之前的安装目录。两个二进制
都添加防火墙规则。选项页复选框（默认开）把 mxserver 注册为
开机自启 Windows 服务；服务以 LocalSystem 运行——mihomo 因此
能创建 TUN 设备——两个根目录都用显式路径（`-data`、
`-profiles`、`-env` 指向 `%AppData%\mxserver`；`-ui`、`-mihomo`
指向 `mxserver.exe` 旁），自定义安装目录也无法把服务与 env
文件拆散。重跑安装器会以当前路径重新注册已有服务。取消勾选则
手工运行 `mxserver.exe`（TUN 需要提权提示；root-kernel helper
是 macOS/Linux 功能，Windows 不用）。同一注册也可从提权提示
手工完成：

```
mxserver.exe service install|uninstall|start|stop|status
mxserver.exe init-env [path]   # 一次性写入 mxserver.env
```

仪表盘：http://127.0.0.1:8081。Windows 上仪表盘内核版本切换
同样可用：下载器抓平台包
（`mihomo-windows-<arch>-<version>.zip`，解压到
`data\kernels\mihomo-<version>.exe`；其他平台 `.gz`），校验其
报告版本一致后切换。孤儿内核回收在 Windows 上同样可用（监听
pid 经 IP Helper API 查找），服务崩溃或重启遗留的 mihomo 在
启动时与 Linux 一样被杀掉——仅当它以我们的密钥应答过；外来
mihomo 不动并警告。

## 更新

仪表盘 UI **在 mxserver 运行中原地更新**——Windows、macOS、Linux
皆然，无需重新打包或重装。fork 以 GitHub Release 发布新 UI 包
（标签 `ui-vX.Y.Z`，资产 `version.json` + `ui.zip`，由
`ui-release` Actions workflow 构建）时，侧边栏面板版本徽章显示
更新提示点；点击后经 mxserver 下载、校验 sha256、替换进 UI
目录（旧包保留为旁边的 `ui.bak`）并刷新页面。包永远是本 fork
自己的构建——绝非上游原版，那会丢掉 Extend 页面、自动切换和
root 内核 UI。内核更新在 Control 页面同理。只有 mxserver 本身
（Go 二进制）仍靠重新部署更新：macOS/Linux
`git pull && make install-server`，Windows 新的
`mxserver-setup.exe`——且 `ui-update` 功能之前的安装需要那一次
最后的重新部署，原地 UI 更新才会亮起。

## 安全说明

- 仅限可信局域网，或在前面放 TLS 反向代理。控制 API 需要 token、
  mihomo API 需要密钥——但注意 `/config.js` 把控制 token 交给
  任何能加载仪表盘的人，所以把“能打开仪表盘”视为“能管理
  profile 和内核”。
- 不要把 8080/9090 原样暴露到公网。

## 已知限制（v1）

- 一个内核、一次一个激活 profile（与 MetaCubeXD 同模型）。
- 订阅导入从服务器直连出去——Cloudflare 机器人墙后的订阅从
  数据中心 IP 会失败，和别处一样。这类 profile 改用文件上传
  （PUT 端点）。
- 激活经 YAML 往返重新渲染配置：*生成*的 `data/config.yaml`
  中注释会丢失。你的存储 profile 文件永不重写。
