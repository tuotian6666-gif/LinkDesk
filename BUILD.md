# 邻键 LinkDesk 2.1

键鼠接在 Windows 上。Windows 发送端使用 Win32 窗口、独立的输入线程和异步网络发送队列。Mac 接收端使用 AppKit、辅助功能授权和 Core Graphics 事件。共享协议、键位映射、断线处理和测试在 `link/`。两台机器可以使用同一可信局域网的私有或链路本地 IPv4，或允许互访的 Tailscale IPv4。

## 2.1 的操作与兼容性

* `link/tailnet.go` 区分普通 LAN 和 100.64.0.0/10，排除保留的服务网段。Windows 对 Tailscale 目标绑定本机隧道 IPv4。Mac 仅在本地隧道地址接受对应来源，继续要求完整配对。地址分类不能代替身份验证。两端均需使用 2.1 才支持此路径。
* `win/tailscale_windows.go` 从标准安装目录的 Tailscale CLI 获取在线 Mac 列表，超时后仍显示局域网结果。只有点击连接才尝试发起 TCP 会话。未在 Tailscale 网络广播。
* 「快速切换」默认将贴边等待阈值设为 65 毫秒，关闭后为 220 毫秒。靠近相邻边时允许额外发出心跳。`link/send.go` 立即发送首个移动，后续移动按 2 毫秒间隔合并。点击、滚动和按键前刷新已积累的位移。连接期间显示心跳往返时间。接收端配对后预热 Core Graphics，不会在进入 Mac 前投递输入。

* Windows 自动列出运行邻键接收端的 Mac，显示名称、地址和可连接、待授权、使用中或旧版状态。可以关闭自动发现，手动刷新或填写地址。发现结果不触发连接，也不会覆盖手填地址。
* `link/layout.go` 将屏幕边长归一化为 0 到 10000。拖动 MacBook 卡片可以在四个方向上以 5% 为步长错位，范围是 −70% 到 +70%。只有重叠部分支持穿越。返回时 Mac 已将比例换算回 Windows 坐标，Windows 将指针落在相邻边内侧。F12 允许在关闭贴边时切换。
* `link/mapping.go` 先查找完全匹配的组合键，再查找单键规则，最后应用基础映射。按住期间沿用最初选中的规则。仅转发输入到 Mac 时应用这些规则。Windows 端用 `%APPDATA%\LinkDesk\settings-v2.json` 保存布局、开关和最多 256 条规则。录入按钮只在获得焦点时接收本窗口的按键消息。
* 两端优先协商 `linkdesk/3`，兼容 `linkdesk/2` 和 `linkdesk/1`。只有协议 3 的会话提供双向纯文本剪贴板。1.0 接收端仅支持左右居中布局，不能使用上下排列或偏移。Mac 仅控制主显示器。

## 从 Windows x64 构建

发行包使用 Go 1.26.12 和 Python 3.14。解压后在带桌面的 Windows 上从 `LinkDesk` 目录打开 PowerShell，确保 `go` 和 `python` 可用。第一次获取依赖需要联网。`build` 仅用于构建产物，四个发布文件会生成在 `build/release`。

```powershell
$ErrorActionPreference = 'Stop'
New-Item -ItemType Directory -Force -Path build/release,build/previews | Out-Null
$env:CGO_ENABLED = '0'
$env:GOOS = 'windows'
$env:GOARCH = 'amd64'
go mod download
if ($LASTEXITCODE) { throw 'module download failed' }
go install github.com/akavel/rsrc@v0.10.2
if ($LASTEXITCODE) { throw 'rsrc installation failed' }
$bin = go env GOBIN
if (!$bin) { $bin = Join-Path (go env GOPATH) bin }
& (Join-Path $bin 'rsrc.exe') -manifest resources/linkdesk.manifest -ico resources/linkdesk.ico -arch amd64 -o win/resources_windows_amd64.syso
if ($LASTEXITCODE) { throw 'Windows resources failed' }
$env:LINKDESK_PREVIEWS = (Resolve-Path build/previews).Path
go test -count=1 -timeout=40s ./link ./win
if ($LASTEXITCODE) { throw 'test failed' }
go vet ./link ./win
if ($LASTEXITCODE) { throw 'Windows vet failed' }
go build -buildvcs=false -trimpath -ldflags='-s -w -H windowsgui' -o build/release/LinkDesk.exe ./win
if ($LASTEXITCODE) { throw 'Windows build failed' }
$env:GOOS = 'darwin'
foreach ($cpu in 'arm64','amd64') {
    $env:GOARCH = $cpu
    go vet ./mac ./link
    if ($LASTEXITCODE) { throw 'macOS vet failed' }
    go build -buildvcs=false -trimpath -ldflags='-s -w' -o "build/linkdesk-$cpu" ./mac
    if ($LASTEXITCODE) { throw 'macOS build failed' }
}
$env:GOOS = 'windows'
$env:GOARCH = 'amd64'
python -m venv build/venv
if ($LASTEXITCODE) { throw 'venv creation failed' }
& ./build/venv/Scripts/python.exe -m pip install apple-platform-py==0.1.0
if ($LASTEXITCODE) { throw 'packaging dependency failed' }
& ./build/venv/Scripts/python.exe -X utf8 resources/package_mac.py build build/release/LinkDesk-Mac.zip
if ($LASTEXITCODE) { throw 'Mac package failed' }
python -X utf8 resources/package_release.py build
if ($LASTEXITCODE) { throw 'source and guide failed' }
```

`resources/art.py` 可以重绘应用图标及旧版插图。2.0 的屏幕布局由 GDI 绘制，构建时无需重绘。`resources/package_mac.py` 调用 apple-platform-py 合并两种架构并进行 ad-hoc 签名，同时校验代码页、资源、元数据和 ZIP 执行权限。这种签名不含 Apple Developer ID 或公证。重新构建后，Mac 的辅助功能权限可能需要重新授予。`resources/package_release.py` 根据本次构建的预览、文件哈希和许可声明生成离线指南，并排除编译缓存和二进制产物。

## 通信与授权

* 自动发现默认开启，Windows 在启动时及空闲期间约每 6 秒向符合条件的本地网段广播带随机值的 UDP 查询。关闭后仍能点「刷新」。Mac 应用运行期间监听 UDP 48571 和 TCP 48571，只响应允许的来源地址。TCP 同时只接受一个活动会话。
* 每次 Mac 启动时生成新的临时证书。双方使用 TLS 1.3，在握手后用 TLS exporter 得到本次连接的 8 位对照数字。此设计依赖用户在两台实体设备上认真比对，未使用公有 CA 或持久信任。任意一端拒绝、超时或关闭，均不进入共享状态。
* Windows 端仅在配对完成后安装低级键鼠钩子。F12 留在本机，普通输入只在 Mac 获得控制时发送。键盘按物理扫描码映射，Mac 负责输入法。每个帧头固定 9 字节，包含事件类型与两个有符号的 32 位大端数值。没有文件或远程命令通道。
* `link/clipboard.go` 的协议 3 在配对后交换会话开关。两端均同意时才访问剪贴板，初始序号作为基线。只在文本消息头后追加 8 字节逻辑版本号和至多 64 KiB 的 UTF-8 文字。切换开关后拒收旧授权对应的延迟数据，避免本机写入再回传。Windows 使用 CF_UNICODETEXT，Mac 使用 NSPasteboard。偏好文件不保存开关、设备列表或剪贴板内容。
* 客户端每 400 毫秒发心跳。断线或超时后 Windows 卸载钩子，Mac 尝试释放仍按住的按键和鼠标键。网络中断后不会自动重新连接。Windows 和 Mac 各自的系统锁屏、休眠通知也会触发断开。

## 验收

`go test ./link` 在本机 TCP 回环上执行 TLS 配对、拒绝、单侧确认后取消、超时、四边布局、侧键映射及断线清理，输入接收用模拟对象。UDP 发现测试仅向本机私有网卡单播，没有可用网卡时会跳过。`go test ./win` 用合成输入检查按键转换、配置读写与副屏返回位置。设置 `LINKDESK_PREVIEWS` 后还会创建隐藏窗口、检查设备选择与录入、导出设备、Tailscale、布局、映射、配对和控制 Mac 六张预览。隐藏下拉框的文字由测试程序读取控件当前值后绘制。上述测试不启用全局钩子。

真机验收时，分别从局域网和 Tailscale 建立连接。先在 Mac 打开空白文本，检查发现状态、拒绝配对、F12、拖选、滚轮、中文输入和侧键。逐一试四个方向与 25% 偏移，确认仅亮线区域可穿越，能回到 Windows 对应边缘。最后检查双向纯文本复制、单端关闭同步和断网后的控制恢复。本次未对 2.1 进行 Mac 真机控制测试，辅助功能、Core Graphics 和跨机网络行为仍需实机验证。
