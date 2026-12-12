<div align="center">

# metacubexd

**Mihomo 仪表盘，官方出品，XD**

为 [Mihomo](https://github.com/MetaCubeX/mihomo)（Clash Meta）打造的现代、美观、功能完整的 Web 仪表盘。

**[在线演示](https://d.metacubex.one)** · [English](README.md)

</div>

---

## ⚡ 快速开始

**只想试试？** 打开 **[https://d.metacubex.one](https://d.metacubex.one)**，填入你的 mihomo 地址和密钥即可。

---

## ✨ 功能

- 📊 实时流量监控与统计
- 🔄 代理组管理与延迟测试
- 📡 连接跟踪与管理
- 📋 规则查看与搜索
- 📝 实时日志流
- 🎨 32 种可选主题，支持自定义颜色覆盖
- 📱 完全响应式，适配移动端
- 🌐 八种语言：English、简体中文、Русский、日本語、한국어、Français、فارسی、العربية

## 🖼️ 预览

<details>
<summary><b>桌面截图</b></summary>

|                           概览                            |                           代理                           |
| :-------------------------------------------------------: | :------------------------------------------------------: |
| <img src="docs/pc/overview.png" alt="overview" width="400" /> | <img src="docs/pc/proxies.png" alt="proxies" width="400" /> |

|                             连接                             |                          规则                          |
| :----------------------------------------------------------: | :----------------------------------------------------: |
| <img src="docs/pc/connections.png" alt="connections" width="400" /> | <img src="docs/pc/rules.png" alt="rules" width="400" /> |

|                         日志                          |                          配置                          |
| :---------------------------------------------------: | :-------------------------------------------------------: |
| <img src="docs/pc/logs.png" alt="logs" width="400" /> | <img src="docs/pc/config.png" alt="config" width="400" /> |

</details>

## 🛠️ 本 fork：mxserver + 自定义功能

这是 MetaCubeXD 的一个 fork，把仪表盘变成一体化服务器。自定义部分在
[`mihomo-server/`](mihomo-server/README.zh-CN.md)：**mxserver**，一个 Go
单二进制，以 sidecar 方式监管 mihomo 内核、托管本仪表盘，并补上
mihomo API 没有的管理层。以下均为 fork 独有功能；上游版本会定期合并，
自定义页面始终保留。

- **全平台运行**：Windows `setup.exe`（二进制/UI 默认装到
  `%ProgramFiles%\mxserver`，状态——data/profiles/`mxserver.env`——
  按用户存放在 `%AppData%\mxserver`，可选开机自启的 LocalSystem
  服务，TUN 可用）、macOS LaunchAgent、Linux systemd/OpenRC。
- **Profiles 页面**：存储、导入（URL 或文件）、切换、刷新订阅；
  激活时渲染 + 校验（`mihomo -t`）+ 热重载，配置有误自动回滚。
- **Control 页面**：内核启动/停止/重启/回滚/恢复、按平台下载并切换
  内核版本（含 Windows zip 包）、geo 数据更新、孤儿内核回收。
- **Extend 页面**：Clash Verge 风格的结构化规则编辑器——
  prepend/append/delete 三个标签页，对所有 profile 生效；全部 37 种
  mihomo 规则类型（带定义和参考表）、逻辑规则（AND/OR/NOT/SUB-RULE）、
  搜索、分页、列排序（MATCH 永远置底）、Advanced 原始文本模式，
  以及 GeoSite 搜索对话框（按域名/分类名查询，域名列表分页）。
- **全局配置覆盖**：配置页的设置立即保存，渲染时覆盖到每个
  profile 之上，重启、重载、订阅刷新都不会丢。包含 TUN 区块，以及
  macOS/Linux 上的**以 root 运行内核**模式：通过一个固定路径的
  helper + 一行精确的 sudoers 授权实现——mxserver 本身保持无特权，
  永远不持有你的密码。
- **代理页**：UDP 与 XUDP 在所有列表/卡片/表格/提示中分开显示；
  协议过滤（全局 + 每组动态漏斗）；关键词 + 协议范围的**自动切换**，
  把组渲染为只含过滤子集的 `url-test`，带覆盖率标签；基于过滤列表的
  操作；表格模式表头排序。
- **UI 原地更新**：fork 的 UI 包发布在 GitHub Releases（`ui-v*`
  标签，Actions 构建 `ui.zip` + `version.json`，sha256 校验）。
  版本徽章出现提示点，一键下载、校验并在 mxserver 运行中替换 UI
  ——Windows、macOS、Linux 通用，无需重新打包或重装，旧包保留可回滚。
- **细节**：全局字号设置（0.7–2.0 rem）、八种语言，以及永远以 env
  为准的密钥处理——env 文件覆盖继承的环境变量，核心重启时重新读取，
  且每次渲染都把密钥强制同步进 `config.yaml`，用 env 密钥登录
  仪表盘永远可用。

安装说明（Windows/macOS/Linux）、控制 API、root 内核模式、更新与
安全注意事项见 [`mihomo-server/README.zh-CN.md`](mihomo-server/README.zh-CN.md)。

<details>
<summary><b>自定义页面（fork）</b></summary>

|                           Extend                            |                           Profiles                           |
| :---------------------------------------------------------: | :------------------------------------------------------------: |
| <img src="docs/pc/extend.png" alt="extend" width="400" /> | <img src="docs/pc/profiles.png" alt="profiles" width="400" /> |

|                           Control                            |
| :----------------------------------------------------------: |
| <img src="docs/pc/control.png" alt="control" width="400" /> |

</details>

## 🔗 官方站点

可使用以下官方托管面板：

| 站点 | URL |
| :--- | :--- |
| 主站 | https://d.metacubex.one |
| GitHub Pages | https://metacubex.github.io/metacubexd |
| Cloudflare Pages | https://metacubexd.pages.dev |

## 🚀 部署

metacubexd 是**托管面板**：静态 Web 资源，指向你自己运行的 mihomo。
内核控制与 profile 功能需要在内核旁运行控制 agent——见本仓库
`mihomo-server/` 目录中的 Go 实现。

### 托管面板（指向你自己的 mihomo）

在 mihomo `config.yaml` 中启用并保护外部控制器：

```yaml
external-controller: 0.0.0.0:9090
secret: <your-secret>
```

绑定 `0.0.0.0` 会在所有网卡上暴露控制器。请用防火墙限制、使用强
密钥，并为仪表盘的准确 origin 配置
[`external-controller-cors`](#自托管时无法连接后端cors)。

然后打开上面任一官方站点，填入 mihomo 的 `{url, secret}`；或通过
`external-ui` 自托管静态资源：

```shell
# 克隆预构建的 gh-pages 分支
git clone https://github.com/metacubex/metacubexd.git -b gh-pages /etc/mihomo/ui

# 在配置中设置 external-ui：
#   external-ui: /etc/mihomo/ui

# 以后更新到最新构建：
git -C /etc/mihomo/ui pull -r
```

单独管理内核的安全起点见
[最小 Mihomo 配置示例](./docs/config.yaml)。在把控制器开放到本机之外
前，请先检查其网络设置。

## 🩺 故障排查

### 自托管时“无法连接后端”（CORS）

仪表盘能打开却连不上 Mihomo 后端——即使外部控制器在浏览器里能直接
访问——原因通常是 **CORS**。

当仪表盘托管在你自己的地址（如 `http://192.168.1.2:8080`）时，浏览器
把到外部控制器（如 `http://192.168.1.2:9090`）的请求视为跨域。
Mihomo 只回答 `external-controller-cors` 白名单中 origin 的跨域请求，
所以仪表盘的请求会被拒绝、连接失败。

把仪表盘 origin 加入 Mihomo `config.yaml` 的白名单：

```yaml
external-controller-cors:
  allow-private-network: true
  allow-origins:
    - 'http://192.168.1.2:8080' # 你的仪表盘地址
    # 或，仅限可信局域网：
    # - '*'
```

> 提示：若仍无法连接，打开浏览器开发者工具（F12）→ 控制台，查看
> CORS 相关错误以确认原因。

## 🛠️ 开发

本仓库是 **Bun monorepo**：

- `packages/ui` — Nuxt 仪表盘与静态托管面板
- `packages/agent` — 共享的 profile、内核与控制 API 逻辑

常用流程的快捷方式在根目录 `Makefile` 中——运行 `make help` 查看。
其中 `make run` 构建并启动 `mihomo-server/` 的 Go 服务器，`make ui`
把仪表盘构建进去，`make test` 运行各包测试。

安装依赖后，按你要改的部分选择：

```shell
bun install

bun run dev      # 仅 UI；连接到已有的 mihomo
```

构建边界刻意明确：

```shell
bun run build:ui   # 静态托管面板输出：packages/ui/.output/public
bun run build      # build:ui

bun run typecheck  # 全部 workspace 类型检查
bun run lint       # workspace lint 脚本
```

## 📚 项目文档

- [贡献指南](./CONTRIBUTING.md)
- [安全策略与私下漏洞报告](./.github/SECURITY.md)
- [领域词汇](./CONTEXT.md)
- [UI 产品原则](./packages/ui/PRODUCT.md)
- [UI 设计系统](./packages/ui/DESIGN.md)
- [Agent 手工冒烟测试](./packages/agent/MANUAL.md)
- [Mihomo 配置示例](./docs/config.yaml)

## ⭐ Star 历史

<a href="https://star-history.dera.page/#metacubex/metacubexd&Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://star-history.dera.page/svg?repos=metacubex/metacubexd&type=Date&theme=dark" />
    <source media="(prefers-color-scheme: light)" srcset="https://star-history.dera.page/svg?repos=metacubex/metacubexd&type=Date" />
    <img alt="Star History Chart" src="https://star-history.dera.page/svg?repos=metacubex/metacubexd&type=Date" width="600" />
  </picture>
</a>

## 👥 贡献者

感谢所有为 metacubexd 贡献的人！

<a href="https://github.com/metacubex/metacubexd/graphs/contributors">
  <img src="https://contrib.rocks/image?repo=metacubex/metacubexd" alt="Contributors" />
</a>

## 📄 许可证

[MIT](./LICENSE)

## 🙏 致谢

- [Nuxt](https://github.com/nuxt/nuxt) - 直观的 Vue 框架
- [Vue.js](https://github.com/vuejs/core) - 渐进式 JavaScript 框架
- [daisyUI](https://github.com/saadeghi/daisyui) - Tailwind CSS 组件
