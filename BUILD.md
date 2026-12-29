# 邻键 LinkDesk 2.3

键鼠接在 Windows 上。Windows 发送端使用 Win32 窗口、独立的输入线程和异步网络发送队列。Mac 接收端使用 AppKit、辅助功能授权和 Core Graphics 事件。共享协议、键位映射、断线处理和测试在 `link/`。两台机器可以使用同一可信局域网的私有或链路本地 IPv4，或允许互访的 Tailscale IPv4。

## 2.3 的设置与升级

* `win/emergency_windows.go` 在录入、拖放、普通切换和键位映射之前处理物理 Ctrl+Alt+Shift+F12。直接取消本地会话、停止拦截、清理输入状态并恢复指针。Mac 在连接关闭或超时时释放仍按住的按钮和键。
* `win/return_windows.go` 根据主屏尺寸和原始增量独立判断返回边，正常越界阈值 8 像素。按键残留或错位时允许持续外推 500 毫秒并累计 80 像素返回。切回保护 320 毫秒。控制 Mac 期间心跳失联约 1.1 秒后本机自动断开。`win/screenshot_windows.go` 保护 Windows 的截屏快捷键，放行本机 Alt+W 并在框选时暂停贴边。
* `link/preferences.go` 只在配对完成后的协议 5 会话运行。Windows 下发带修订号的 7 字节设置内容，Mac 仅能回送指定字段。两边同时编辑时，以 Windows 较新版本为准。修改写入 Windows 配置，当前操作沿用原返回方式。自定义映射、地址、剪贴板与文件权限不参与同步。
* `link/files.go` 提供双向窗口拖放，接收端逐批确认。Windows 到 Mac 的跨屏桌面复制仅限本次连接授权，接收端首次确认后才可保存。传输时按批校验 SHA-256。贴边预热或刚进入时，文件发送在途上限从 8 × 16 KiB 收紧至 2 × 4 KiB，已发出的数据仍须等待确认。
* `win/switch_windows.go` 支持开关、单键、组合键、中键和侧键。沿用 `settings-v2.json`，旧配置会采用启用 F12、关闭摇动放大的默认值。按键录入只在按钮获得焦点时处理。普通映射和切换冲突时切换优先。关闭快捷键和贴边后仅保留连接，键鼠在 Windows。
* `win/locator_windows.go` 在启用时每 16 毫秒采样本机指针。600 毫秒内连续四次跨过位移阈值并反向，触发短暂的约 3.2 倍放大。使用原生指针图像、实际热点和可穿透的透明窗口，不修改系统指针方案。关闭后停止计时，不把轨迹存盘。
* `updater/` 在启动时及每 24 小时读取固定仓库的正式版发布信息，失败约一小时后重试。网络请求仅包含通用请求头和应用版本。只有用户确认、无配对或控制会话时才下载。按系统选用 `LinkDesk.exe` 或 `LinkDesk-Mac.zip`。依赖 GitHub API 提供的 `sha256:` 摘要及准确大小，缺失时拒绝安装。限制 HTTPS 重定向、文件大小和 Mac 解压清单，检查 Windows PE 清单或 Mac bundle ID、版本及本机 codesign 验证结果。安装使用同一文件系统下的备份目录，替换或启动调用失败时尝试还原。进程启动后发生的崩溃需要手动回退。
* 后续发布时同步更新 `updater.Version`、窗口与文档版本、Windows manifest 四段版本、Mac 的三段版本和递增构建号。使用 `v主.次.补丁` 正式标签，保持两个安装附件的名称不变。GitHub 摘要不能独立验证发布者身份。自动升级依赖公开正式版，2.1 及以前版本须先手动更新。

## 2.1 以来的操作与兼容性

* `link/tailnet.go` 区分普通 LAN 和 100.64.0.0/10，排除保留的服务网段。Windows 对 Tailscale 目标绑定本机隧道 IPv4。Mac 仅在本地隧道地址接受对应来源，继续要求完整配对。地址分类不能代替身份验证。两端均需使用 2.1 或更高版本才支持此路径。
* `win/tailscale_windows.go` 从标准安装目录的 Tailscale CLI 获取在线 Mac 列表，超时后仍显示局域网结果。只有点击连接才尝试发起 TCP 会话。未在 Tailscale 网络广播。
* 「快速切换」默认将贴边等待阈值设为 24 毫秒，关闭后为 220 毫秒。靠近相邻边时允许额外发出心跳。`link/send.go` 立即发送首个移动，进入后 180 毫秒内按 1 毫秒间隔合并，之后按 2 毫秒合并。点击、滚动和按键前刷新已积累的位移。连接期间显示心跳往返时间。接收端配对后预热 Core Graphics，不会在进入 Mac 前投递输入。

* Windows 自动列出运行邻键接收端的 Mac，显示名称、地址和可连接、待授权、使用中或旧版状态。可以关闭自动发现，手动刷新或填写地址。发现结果不触发连接，也不会覆盖手填地址。
* `link/layout.go` 将屏幕边长归一化为 0 到 10000。拖动 MacBook 卡片可以在四个方向上以 5% 为步长错位，范围是 −70% 到 +70%。只有重叠部分支持穿越。返回时 Mac 已将比例换算回 Windows 坐标，Windows 将指针落在相邻边内侧。启用切换快捷键后允许在关闭贴边时切换。
* `link/mapping.go` 先查找完全匹配的组合键，再查找单键规则，最后应用基础映射。按住期间沿用最初选中的规则。仅转发输入到 Mac 时应用这些规则。Windows 端用 `%APPDATA%\LinkDesk\settings-v2.json` 保存布局、开关和最多 256 条规则。录入按钮只在获得焦点时接收本窗口的按键消息。
* 两端优先协商 `linkdesk/5`，兼容协议 4、3、2、1。协议 3 起支持双向纯文本剪贴板，4 起支持文件，5 支持配对设置与主屏尺寸通知。1.0 接收端仅支持左右居中布局，不能使用上下排列或偏移。Mac 仅控制主显示器。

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
go test -count=1 -timeout=40s ./link ./win ./updater
if ($LASTEXITCODE) { throw 'test failed' }
go vet ./link ./win ./updater
if ($LASTEXITCODE) { throw 'Windows vet failed' }
go build -buildvcs=false -trimpath -ldflags='-s -w -H windowsgui' -o build/release/LinkDesk.exe ./win
if ($LASTEXITCODE) { throw 'Windows build failed' }
$env:GOOS = 'darwin'
foreach ($cpu in 'arm64','amd64') {
    $env:GOARCH = $cpu
    go vet ./mac ./link ./updater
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
* Windows 端仅在配对完成后安装低级键鼠钩子。启用并精确匹配的切换快捷键由本机处理，普通输入只在 Mac 获得控制时发送。键盘按物理扫描码映射，Mac 负责输入法。每个帧头固定 9 字节，包含事件类型与两个有符号的 32 位大端数值。文件与配对设置使用独立消息类型。
* `link/clipboard.go` 的协议 3 在配对后交换会话开关。两端均同意时才访问剪贴板，初始序号作为基线。只在文本消息头后追加 8 字节逻辑版本号和至多 64 KiB 的 UTF-8 文字。切换开关后拒收旧授权对应的延迟数据，避免本机写入再回传。Windows 使用 CF_UNICODETEXT，Mac 使用 NSPasteboard。偏好文件不保存开关、设备列表或剪贴板内容。
* 客户端每 200 毫秒发心跳。断线或超时后 Windows 卸载钩子，Mac 尝试释放仍按住的按键和鼠标键。网络中断后不会自动重新连接。Windows 和 Mac 各自的系统锁屏、休眠通知也会触发断开。

## 验收

`go test ./link` 在本机 TCP 回环上执行 TLS 配对、拒绝、单侧确认后取消、超时、四边布局、侧键映射及断线清理，输入接收用模拟对象。UDP 发现测试仅向本机私有网卡单播，没有可用网卡时会跳过。`go test ./win` 用合成输入检查按键转换、配置读写与副屏返回位置。设置 `LINKDESK_PREVIEWS` 后还会创建隐藏窗口、检查设备选择与录入、导出设备、Tailscale、布局、映射、配对和控制 Mac 六张预览。隐藏下拉框的文字由测试程序读取控件当前值后绘制。上述测试不启用全局钩子。

`go test ./updater` 使用模拟 HTTP 数据及测试临时文件，验证版本、来源、校验、同意、备份及恢复。`go test ./win` 额外覆盖老配置、组合键与长按、合成摇动轨迹及隐藏原生指针图层。复建时可以比较 Windows EXE、两个 Mac 切片与 ZIP 内部文件。ZIP 记录打包时间，指南嵌入相应哈希。

真机验收时，先确认两端已换成 2.3。验证 Mac 设置保存、接收授权隔离、Windows 自定义 Alt+W 和系统截图、四向持续外推、关闭普通快捷键后的紧急断开与重连。随后分别从局域网和 Tailscale 建立连接。先在 Mac 打开空白文本，检查发现状态、拒绝配对、默认 F12、自定义组合键、关闭快捷键、摇动查找、拖选、滚轮、中文输入和侧键。逐一试四个方向与 25% 偏移，确认仅亮线区域可穿越，能回到 Windows 对应边缘。最后检查双向纯文本复制、单端关闭同步和断网后的控制恢复。本次未对 2.3 进行 Mac 真机控制或线上更新测试，辅助功能、Core Graphics 和跨机网络行为仍需实机验证。
