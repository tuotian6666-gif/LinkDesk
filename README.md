# 邻键 · LinkDesk

把一套键盘和鼠标接在 Windows 电脑上，将指针推到屏幕边缘，就能通过局域网或 Tailscale 操作 MacBook。按 **F12** 可以在两台电脑之间切换。

[下载 2.1](https://github.com/tuotian6666-gif/LinkDesk/releases/tag/v2.1.0) · [中文图文指南](https://github.com/tuotian6666-gif/LinkDesk/releases/download/v2.1.0/LinkDesk-Guide-zh-CN.html) · [从源码构建](BUILD.md)

| Windows 发送端 | Mac 接收端 |
| --- | --- |
| [下载 LinkDesk.exe](https://github.com/tuotian6666-gif/LinkDesk/releases/download/v2.1.0/LinkDesk.exe) | [下载 LinkDesk-Mac.zip](https://github.com/tuotian6666-gif/LinkDesk/releases/download/v2.1.0/LinkDesk-Mac.zip) |
| Windows 10 / 11 x64 | macOS 12 或更高版本，支持 Apple 芯片和 Intel |

## 第一次连接

1. 让两台电脑连到同一个可信局域网，或让两端都连接到可以互访的 Tailscale 网络。如果正在运行旧版，请先退出旧版。
2. 在 Mac 上解压 `LinkDesk-Mac.zip`，将 `LinkDesk.app` 拖入“应用程序”并打开。点击「打开辅助功能设置」，为当前应用授权。
3. 在 Windows 上运行 `LinkDesk.exe`。从列表中选择自己的 Mac，核对地址并点击「连接 MacBook」。也可以手动输入 Mac 窗口显示的 IPv4 地址。
4. 仅在请求由你发起且两个屏幕的 **8 位数字完全一致** 时，在两端分别确认。松开其他按键，按 **F12** 试一次往返。

> Windows 程序没有发布者签名。Mac 使用本地 ad-hoc 签名，未经 Apple 公证。请核对 [发行页](https://github.com/tuotian6666-gif/LinkDesk/releases/tag/v2.1.0) 上的 SHA-256。当前版本尚未完成 Mac 真机联调。

## 用 Tailscale 连接

两端都使用邻键 2.1。Windows 下拉框中的 **Tailscale · 设备名 · 100.x · 在线** 表示这台 Mac 的 Tailscale 在线，还需要在 Mac 上打开邻键并允许辅助功能。若同一台 Mac 有两条记录，选择标有 Tailscale 的一条即可指定路径。也可以粘贴 Mac 的 Tailscale IPv4 地址。

- Windows 通过标准安装目录的 `tailscale.exe status --json` 读取可见的在线 Mac。未安装命令行工具时仍可手填地址。设备列表不会保存到磁盘，邻键不会遍历或扫描 Tailscale 网段。
- Mac 需允许 Tailscale 入站连接，网络访问策略和防火墙需允许 Windows 到 Mac 的 TCP 48571。Tailscale 上不依赖 UDP 广播。暂不支持仅有 IPv6 的网络。
- 顶部显示本次连接的路径和心跳往返时间。遇到抖动，可用 `tailscale ping <Mac 的 Tailscale IPv4>` 检查连接路径。两机在同一路由器下时，也可分别测试局域网与 Tailscale，选择往返时间更稳定的地址。

## 设备、布局与按键

| 自动发现 | 拖动屏幕 | 快捷键映射 |
| :---: | :---: | :---: |
| ![从列表选择在线的 Tailscale Mac](docs/devices.png) | ![MacBook 在 Windows 上方向右偏移 25%](docs/layout.png) | ![自定义鼠标侧键和 Alt 加 Tab](docs/mapping.png) |

以上是使用模拟设备生成的 Windows 界面预览。请以自己电脑上显示的设备名和地址为准。

- **自动发现** 默认开启。空闲时约每 6 秒刷新一次，列表显示可连接、待授权、使用中或旧版。发现设备后仍需手动配对。
- **屏幕布局** 支持左、右、上、下四个方向。拖动 MacBook 卡片可沿边错开最多 70%。亮线标出可穿越区域。「快速切换」默认开启，贴边等待阈值为 65 毫秒，关闭后恢复为 220 毫秒，从 Mac 相邻边缘向外推即可返回。
- **按键映射** 默认把 Ctrl 映射为 Command，Alt 映射为 Option。可录入组合键、设置中键和侧键，或直接选择示例。点击「保存规则」后，下次切换到 Mac 时生效。F12 专用于切换。

## 双向复制粘贴

两端均使用 2.1 并配对后，在 Windows 的「设备与屏幕」勾选 **同步剪贴板**，再在 Mac 点 **开启剪贴板同步**。Windows 显示「剪贴板同步中」后，复制一段新文字，切换电脑并粘贴。Mac 复制到 Windows 也按同样方式操作。若系统提示剪贴板权限，请确认后再授权。

- 每次连接默认关闭。只同步双方都开启后新复制的纯文本，每次最多 64 KiB（UTF-8）。不发送之前的内容、图片、文件和格式信息。
- 两端都会替换当前剪贴板。F12 只切换控制权，剪贴板会继续同步。复制密码、验证码或其他敏感内容前请先在任意一端关闭同步。已复制到系统剪贴板的内容不会因断开而自动清除。

## 网络与隐私

- 局域网使用私有或链路本地 IPv4。局域网查找使用 UDP 48571，连接使用 TCP 48571。无需将端口映射到公网。若无法发现设备，请检查访客网络隔离、VPN 和防火墙。
- 配对使用 TLS 1.3 和每次连接独立的对照数字。设备名称和 IP 只帮助定位设备，身份核对依赖用户检查两端数字。拒绝陌生请求，断线后重新配对。
- 只有配对成功并切换到 Mac 时才转发普通键鼠输入。邻键不记录输入历史或剪贴板内容，不传输文件。开启双向剪贴板后，纯文本通过配对的加密连接传输。Windows 偏好设置保存在 `%APPDATA%\LinkDesk\settings-v2.json`。
- 当前仅支持 Windows 键鼠控制 Mac 主显示器。按 F12 返回 Windows 后点击「断开连接」，或用 Mac 触控板断开。关闭 Mac 应用即可停止接收。

## 开发与验证

`link/` 包含共享协议、设备发现、屏幕坐标和键位映射。`win/` 包含 Win32 窗口和输入处理。`mac/` 使用 AppKit 和 Core Graphics。完整步骤见 [BUILD.md](BUILD.md)，第三方许可见 [NOTICE.txt](NOTICE.txt)。

2.1 在 Windows 上通过 34 项自动化测试，覆盖本机 UDP、模拟剪贴板双向同步、TLS 回环配对、断线清理、四向返回、按键规则和隐藏窗口控件。已从发行源码包重建两端程序，核对 Mac 双架构与包内执行权限。已在本机验证 Tailscale 的 Mac 枚举和隧道地址绑定。完整跨机配对、辅助功能授权、原生剪贴板、实际切换耗时和键鼠手感仍需在目标 Mac 上验证。
