# ChromeGo-PET

ChromeGo 的桌面宠物版启动器：一只 Q 版角色悬浮在桌面角落，自动按顺序检测 ChromeGo 的 1~8 号翻墙脚本，连通后换表情并告诉你当前用的是哪个代理。

> 放置到 ChromeGo 根目录即可使用，无需安装。

## 特性

- **三态角色**：待机（睡觉）、检测中（提灯出门）、已连接（魔法阵）三张立绘随状态切换。
- **消息框可折叠**：默认只显示角色；右键菜单「展开状态 / 折叠状态」切换。展开后消息框优先出现在角色右侧，右侧空间不足时自动改到左侧，角色位置始终不动；框内显示当前测试脚本或已用代理。
- **自动检测**：按编号 1→8 依次尝试本地 `.cmd` 脚本对应的核心程序，跳过原脚本里的 UAC、`choice` 提示和浏览器弹窗；优先复测上次成功的协议。
- **真实可用才报成功**：通过对应本地代理端口（HTTP CONNECT / SOCKS5）访问 `www.google.com/generate_204`，忽略 Google 302 验证码跳转，只有代理链路真正可用才判定成功。
- **桌面交互**：任意位置左键拖动；双击开启 / 停止；右键主题色菜单（展开状态、立即重连、停止代理、打开 Chrome、复位按钮位置、退出）。
- **稳定保护**：启停切换期间忽略重复双击，进程树递归清理，异常兜底。
- **托盘图标**：悬停显示当前状态、测试脚本与代理地址；右键托盘图标弹出同款主题菜单（展开/折叠、重连、停止、打开 Chrome、退出等），双击托盘图标复位宠物位置，资源管理器重启后自动恢复图标。
- **心跳守护**：已连接时每 30 秒探测一次，连续失败自动切换下一个协议。

## 目录结构

```
ChromeGo/
├─ ChromeGo-VPN.exe        # 主程序（Go 1.27 编译，单文件约 6MB）
├─ vpn-pet/
│   ├─ main.go             # 全部源码（单文件 Go，Win32 API 原生实现）
│   ├─ go.mod              # Go 模块定义
│   ├─ build.bat           # 一键编译脚本（双击生成上级目录的 ChromeGo-VPN.exe）
│   ├─ logo.ico            # 应用图标（多尺寸 ICO）
│   ├─ rsrc_windows_amd64.syso  # 内嵌图标资源（编译时由 rsrc 生成）
│   └─ imgs/               # 角色与消息框素材（运行期读取）
│       ├─ cheking.png     # 检测中
│       ├─ running.png     # 已连接
│       ├─ stopped.png     # 待机
│       ├─ messagebox.png  # 消息框
│       └─ logo.png        # 应用图标原图
├─ 1.clash.meta翻墙.cmd    # 以下为 ChromeGo 原包文件
├─ 2.Xray翻墙.cmd
├─ ...
└─ 8.mieru翻墙.cmd
```

运行期还会生成（已在 `.gitignore` 中忽略）：

- `vpn-pet/vpn_gui.log`：运行日志
- `vpn_state.json`：记忆上次成功的协议编号

## 使用方法

1. 把 `ChromeGo-VPN.exe` 和 `vpn-pet/` 一起放到 ChromeGo 根目录（与 `1.clash.meta翻墙.cmd` 等脚本同级）。
2. 双击 `ChromeGo-VPN.exe`，首次会请求管理员权限（用于创建代理进程与清理残留）。
3. 程序启动后自动检测；右键菜单可展开状态框、重连、停止或退出。

> 若 `vpn-pet/imgs` 缺失，程序会自动退回旧版黑底胶囊按钮，仍可正常使用。

## 编译

需要安装 Go（仅 Windows，源码模块声明为 go 1.21+，已验证 Go 1.27 可编译）。

**方式一（推荐）**：先退出正在运行的 `ChromeGo-VPN.exe`，双击 `vpn-pet/build.bat`，脚本会自动检查环境并生成项目根目录下的 `ChromeGo-VPN.exe`。

**方式二（命令行）**：

```powershell
cd vpn-pet
go build -ldflags "-s -w -H=windowsgui" -o ../ChromeGo-VPN.exe .
```

- 必须用 `go build .`（不能只写 `main.go`），这样才会把 `rsrc_windows_amd64.syso` 里的图标资源链接进去。
- `rsrc_windows_amd64.syso` 由 `logo.ico` 生成：`rsrc -ico logo.ico -o rsrc_windows_amd64.syso`；exe 文件图标、悬浮窗图标与托盘图标都使用这个图标。
- 无第三方依赖，只用 Go 标准库和系统 DLL（user32 / gdi32 / shell32 / wininet / advapi32 等）。

## 说明

- 节点配置由 ChromeGo 原包各脚本的 `ip_Update` 维护，本程序不执行 IP 更新；如全部协议都不可用，请先运行原脚本更新节点。
- 本仓库仅用于学习交流，请遵守所在地区法律法规。
