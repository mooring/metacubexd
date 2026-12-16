# macOS 服务安装

在 macOS 上以登录用户运行 `make install-server`，命令内部完成以下步骤：

1. 构建 mxserver 和仪表盘。
2. 检查 `gui/<用户 UID>/com.metacubexd.mxserver` 是否已加载；若已加载，
   用 `launchctl bootout` 停止并卸载。卸载失败则中止安装。
3. 安装二进制、UI、root helper，保留已有状态和 env 文件，并生成新 plist。
4. 用 `launchctl bootstrap` 加载新服务；加载失败则返回安装错误。

首次安装也会自动加载服务，无需手动运行 launchctl。升级时服务会短暂中断；
如果卸载后的安装步骤失败，修复错误后重新执行 `make install-server`。

## 修改原因与设计逻辑

替换可执行文件或 plist 可能触发 macOS 更新后台任务登记，而已加载的
launchd 服务仍引用旧记录，造成 `Launch Constraint Violation` 或
`Unable to get updated LWCR`。安装前卸载、安装后重新加载，让服务按新文件
重新登记，避免继续沿用旧的后台任务引用。

此流程仅适用于 macOS 的实际系统安装。设置 `DESTDIR` 时只暂存文件，
不会调用 launchctl。Linux 的 systemd/OpenRC 安装流程保持原样。
