# My-LiveHub

My-LiveHub 是面向 Windows 10/11 64 位系统的本地直播互动与媒体辅助平台。项目以 Go 为核心，使用 Wails v3 提供桌面宿主和前后端桥接，前端采用 Vue 3、TypeScript、Vite 与 Element Plus。它将直播平台接入、互动事件、业务模块、媒体播放和 OBS 浏览器展示整合在一个 Windows 桌面应用中。

本文以当前工作分支的代码实现和自动化验证为依据，介绍项目已实现能力、运行方式和开发入口。具体功能仍受平台权限、网络、外部软件、模块配置和运行状态影响；尚未实现或未经验证的能力不会描述为已交付功能。

## 项目当前状态

- **桌面应用**：Go + Wails v3，面向 Windows 10/11 x64。
- **管理前端**：Vue 3 + TypeScript + Vite + Element Plus。
- **直播互动**：平台连接、互动事件接收与分发、规则处理、用户信息和模拟事件工具。
- **音乐系统**：独立 HTMLAudio 播放、音源搜索、点歌队列、播放历史、歌单、歌词和JS 音源兼容运行时。
- **脚本运行时**：嵌入式 QuickJS-NG，不依赖 Node.js 执行音源脚本。
- **媒体与展示**：视频点播、语音播报、Live2D、LOL Hex（海克斯大乱斗）、LOL TFT（云顶之弈）、综合展示布局及 OBS 浏览器来源接入。
- **交付方式**：提供 Windows 安装版和解压版；支持应用内正式版更新流程。

功能入口是否可用取决于对应模块是否启用、是否完成账号与资源配置，以及外部服务是否可连接。

## 功能一览

### 直播与互动

- 管理支持的平台连接和相关账号配置。
- 接收并展示直播弹幕及其他平台互动事件。
- 通过统一事件处理路径向业务模块分发事件。
- 配置互动规则和触发行为。
- 查看互动用户信息。
- 使用事件模拟器构造测试事件，验证规则和下游模块。
- 查看模块状态，并对支持动态启停的模块执行管理操作。

平台支持范围、鉴权方式和事件类型以当前平台适配器实现及客户端配置为准。使用真实直播功能需要相应平台账号、网络访问权限及必要的登录授权。

### 音乐中心

音乐模块由 Go 侧业务服务与浏览器侧音频播放共同组成，实际播放使用应用内 HTMLAudio，不需要启动外部播放器。

当前能力包括：

- 聚合多个音源的歌曲搜索结果，并保留歌曲来源信息。
- 点歌、手动选歌和统一播放队列管理。
- 播放、暂停、继续、切歌、进度与音量控制。
- 播放历史、歌单及歌单播放编排。
- 歌词获取、同步歌词展示、歌词详情和独立歌词展示层。
- 按播放资源情况使用媒体代理，支持相应请求头、Range 请求及响度处理通路。
- 导入、启用、停用和管理兼容的 JS 音源脚本。

**播放与音源的边界：** 音源负责搜索和解析播放资源；MusicService 负责队列、历史、歌单及播放生命周期；前端 HTMLAudio 负责实际播放。播放地址解析成功并不保证上游媒体一定可用，播放失败或资源过期仍需由播放流程处理。

#### 音源与 QuickJS-NG

-  JS 音源运行在嵌入式 QuickJS-NG 原生运行时中。
- 不需要洛雪安装或启动音乐桌面客户端，也不通过 Node.js、V8 或外部浏览器执行脚本。
- 生产运行时由 Go 宿主注册受控 API，并管理脚本初始化、Action 调度、超时和资源释放。
- 内置搜索适配器覆盖 QQ、酷我、酷狗、网易云和咪咕等平台；导入脚本可按其声明能力提供或扩展相应 Action。
- 脚本混淆处理使用持久化缓存；缓存与脚本源码摘要及缓存版本关联，命中后仍保留必要的校验步骤。
- 脚本 HTTP 请求通过宿主受控网络能力执行，生产路径对目标地址和连接地址实施安全校验。

“兼容洛雪音源”指兼容相应 JS 脚本格式与 API 约定，不代表依赖洛雪桌面客户端，也不意味着每个第三方脚本的所有 Action 都能在本项目中使用。脚本能力以导入后的识别结果和实际测试为准。

### 视频、语音与展示

- **视频播放**：视频点播请求、播放队列及播放状态管理。
- **语音播报**：语音相关配置、请求与播放控制。
- **Live2D**：模型展示及相关控制，需按模块要求准备模型资源。
- **LOL Hex**：内置海克斯大乱斗识别、战绩展示和相关综合展示组件。
- **LOL TFT**：获取国服云顶之弈段位与对局历史，支持单人排位、双人排位及普通匹配的独立战绩统计和批次管理；提供 TFT 专属海克斯索引、截图 OCR 识别及 OBS 透明展示页面。
- **综合展示与布局**：管理展示布局及其组件，可通过 OBS 浏览器来源呈现。
- **扩展中心**：当前保留管理入口页面；扩展发现、安装、更新、权限与独立进程管理尚未实现。
- **日志与监控**：查看运行日志、诊断信息和系统运行状态。

各模块的具体功能以客户端页面和当前实现为准。OBS Studio、Live2D 模型等属于按需准备的外部软件或资源，不会随应用自动安装。

## 技术架构

| 层次 | 技术 / 实现 | 主要职责 |
|---|---|---|
| 桌面宿主 | Go、Wails v3 | 应用入口、窗口生命周期、服务注册、前后端桥接 |
| 前端 | Vue 3、TypeScript、Vue Router、Element Plus、Vite | 管理页面、播放器 UI、歌词与展示组件 |
| 业务服务 | Go `app/internal` | 配置、平台接入、事件、语音、音乐、媒体资源和桌面业务 |
| 音源脚本运行时 | QuickJS-NG 原生运行时 | 在受控宿主 API 下执行 JS 音源 |
| 音乐播放 | 浏览器 HTMLAudio / Web Audio | 实际音频播放、播放状态和响度处理 |
| 桌面 Web 运行环境 | Windows WebView2 Runtime | 承载 Wails 前端界面 |
| 本地数据 | JSON 配置与文件系统 | 默认配置覆盖、脚本数据、缓存、日志和凭据 |

My-LiveHub 不是 Electron + Node.js 桌面应用。QuickJS-NG 是嵌入式脚本运行时，不是音频播放器。音乐实际播放由应用内 HTMLAudio 完成，不通过隐藏 mpv 进程播放。

## 下载与运行环境

My-LiveHub 面向 Windows 10/11 64 位系统，提供安装版和解压版。请从项目 GitHub Releases 页面获取正式发行包：

[GitHub Releases](https://github.com/dongguo4812/My-LiveHub/releases)

### 安装版

1. 下载 `My-LiveHub-Setup.exe`。
2. 双击运行安装程序并按提示完成安装。
3. 从桌面快捷方式或开始菜单启动 My-LiveHub。

安装版默认安装到当前用户目录下的 `%LOCALAPPDATA%\\Programs\\My-LiveHub`，无需管理员权限。

### 解压版

1. 下载 `My-LiveHub-Portable.zip`。
2. 将压缩包完整解压到有读写权限的目录。
3. 进入解压后的 `My-LiveHub` 文件夹，运行 `My-LiveHub.exe`。

解压版不需要安装程序。请保留压缩包中的完整目录结构，不要只提取 EXE 单文件运行。建议将程序放在长期使用的固定目录中。

### WebView2 Runtime

Wails v3 使用 Microsoft Edge WebView2 Runtime 显示桌面界面：

- Windows 11 通常已预装 WebView2 Runtime。
- Windows 10 若尚未安装，需要先安装 WebView2 Runtime。
- 安装版和解压版均需要该运行环境；安装包当前不会自动安装 WebView2 Runtime。

微软官方下载页面：[Evergreen WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/)

### 按需准备的外部软件与资源

以下内容不是启动 My-LiveHub 的统一前置条件，仅在使用对应功能时需要：

- **OBS Studio**：需要将浏览器展示页面或相关画面接入 OBS 时安装并配置。
- **Live2D 模型资源**：使用 Live2D 展示时，按模块要求准备并配置模型。
- **直播平台账号与网络权限**：使用对应平台连接、弹幕和互动能力时完成登录授权并确保网络可用。

## 应用更新与用户数据

正式版通过 `v*` 格式的 Git Tag 发布。Release 工作流构建 Windows 安装版和解压版，并提供：

- `My-LiveHub-Setup.exe`：Windows 安装包。
- `My-LiveHub-Portable.zip`：完整解压包。
- `My-LiveHub-windows-amd64.zip`：独立 Windows 运行时压缩包，供手动部署使用；应用内更新器按安装方式下载 Portable ZIP 或 Setup EXE。
- `SHA256SUMS`：发行文件校验和。

应用内更新器可从系统托盘菜单的“检查更新”入口启动，检查 GitHub 最新正式版、展示版本说明和下载进度，并通过 `SHA256SUMS` 校验更新文件。更新完成后按提示重启应用以完成替换。

正式版可写数据根目录因安装方式而异：解压版位于 EXE 所在目录；安装版位于当前用户的 `%APPDATA%/My-LiveHub/`。两者均使用以下目录：

| 数据 | 路径 |
|---|---|
| 本机配置 | `config/local/` |
| 缓存及模块数据 | `cache/`（模块数据分别位于 `cache/lolhex/`、`cache/tft/` 等子目录） |
| 日志 | `logs/` |
| 临时文件 | `cache/temp/` |
| 登录凭据 | `cache/secure/` |

更新程序时请保留对应数据根目录。卸载安装版也会保留用户数据目录；如需彻底清除数据，请在确认备份后自行处理对应目录。

## 目录结构与说明

开发环境和正式环境分别使用独立的目录结构。每个环境先展示完整目录树，再用表格逐项说明目录和文件的用途。

### 开发环境

```text
app/
├── config/
│   ├── default/
│   └── local/
├── cache/
│   ├── secure/
│   ├── temp/
│   ├── live2d/
│   │   └── models/
│   ├── lolhex/
│   │   └── screenshots/inbox/
│   ├── tft/
│   │   ├── history/
│   │   ├── capture/
│   │   ├── augments/
│   │   │   ├── sets/
│   │   │   ├── icons/
│   │   │   ├── screenshots/
│   │   │   ├── client_version.json
│   │   │   └── recognition-history.json
│   │   └── rank-icons/
│   └── media-resources/
├── logs/
├── internal/
│   ├── config/
│   ├── core/
│   ├── danmaku/
│   ├── desktop/
│   ├── events/
│   ├── logging/
│   ├── lolhex/
│   │   ├── templates/
│   │   └── static/
│   ├── media/
│   ├── music/
│   ├── platform/
│   ├── shared/
│   │   ├── ocr/
│   │   │   ├── diagnostics.go
│   │   │   ├── service.go
│   │   │   └── runtime/
│   │   │       ├── worker.py
│   │   │       └── requirements.txt
│   │   ├── python/              # 本机生成，不提交
│   │   │   ├── python.exe
│   │   │   ├── pythonw.exe
│   │   │   ├── DLLs/
│   │   │   ├── Lib/site-packages/
│   │   │   └── tcl/
│   │   ├── lcu/
│   │   │   ├── discovery.go
│   │   │   ├── process_other.go
│   │   │   ├── process_windows.go
│   │   │   └── service.go
│   │   ├── screenshot_selector/
│   │   │   ├── screenshot_selector.py
│   │   │   ├── shared_selector_launcher.py
│   │   │   ├── shared_selector_worker.py
│   │   │   ├── requirements.txt
│   │   │   └── tests/
│   │   ├── lifecycle.go
│   │   └── screenshot.go
│   ├── singleinstance/
│   ├── tft/
│   └── voice/
└── frontend/
    └── src/
        ├── views/
        ├── components/
        └── services/
```

| 目录 | 用途 |
|---|---|
| `app/config/default/` | 随源码维护并随应用提供的默认配置。 |
| `app/config/local/` | 当前开发环境的本机配置覆盖；新增默认配置项必须在启动时自动补入并立即持久化。 |
| `app/cache/` | 开发环境缓存及模块长期数据的统一根目录，包含 `lolhex/`、`tft/`、`live2d/` 和 `media-resources/` 等模块子目录。 |
| `app/cache/lolhex/` | LOL Hex 卡片状态、海克斯资源、战绩、英雄图标和截图。 |
| `app/cache/tft/` | TFT 战绩、截图区域、海克斯索引与图标、段位图标。 |
| `app/cache/secure/` | Cookie、令牌等敏感凭据。 |
| `app/cache/temp/` | 可安全清理的临时工作文件。 |
| `app/logs/` | 应用统一日志；内置模块共用主程序日志系统。 |
| `app/internal/config/` | 配置加载与路径管理。 |
| `app/internal/core/` | 核心服务与基础能力。 |
| `app/internal/danmaku/` | 弹幕相关服务。 |
| `app/internal/desktop/` | Wails 桌面宿主。 |
| `app/internal/events/` | 互动事件处理与分发。 |
| `app/internal/logging/` | 日志基础设施。 |
| `app/internal/lolhex/` | LOL Hex Go 业务模块；页面模板和样式通过 Go embed 随主程序编译。 |
| `app/internal/lolhex/templates/` | LOL Hex 管理页、展示页和战绩条 HTML 模板源码。 |
| `app/internal/lolhex/static/` | LOL Hex 页面样式源码。 |
| `app/internal/media/` | 媒体服务。 |
| `app/internal/music/` | 音乐模块。 |
| `app/internal/platform/` | 直播平台适配。 |
| `app/internal/shared/` | 开发环境共享代码根目录，包含 LCU 服务、游戏模块生命周期管理、截图服务及截图选择器源码；与正式环境的 `modules/shared/` 是不同目录。 |
| `app/internal/shared/ocr/` | Hex 和 TFT 共用的 OCR 服务；Go 层负责管理 Worker，Python Worker 负责实际图像识别。 |
| `app/internal/shared/ocr/runtime/` | OCR Python Worker 源码和依赖清单；开发与正式环境均由同一随包 CPython 直接执行。 |
| `app/internal/shared/python/` | 开发环境由启动准备脚本生成的完整 CPython 运行时及共享依赖，不提交到 Git；正式包对应 `modules/shared/python/`。 |
| `app/internal/shared/lcu/` | LOL 客户端 LCU 发现、认证信息管理、Gameflow 状态监控及本地 IPC 服务，供 LOL Hex 和 TFT 共用。 |
| `app/internal/shared/screenshot_selector/` | Hex 和 TFT 共用的截图选择器 Python Worker 源码、管理员提权启动器及依赖清单。 |
| `app/internal/shared/lifecycle.go` | 管理共享游戏服务的启动、停止、占用和模块间互斥生命周期。 |
| `app/internal/shared/screenshot.go` | 管理共享截图选择器 Worker 的启动、停止、触发和截图事件。 |
| `app/internal/singleinstance/` | 单实例控制。 |
| `app/internal/tft/` | TFT 模块。 |
| `app/internal/voice/` | 语音服务。 |
| `app/frontend/src/views/` | Vue 页面。 |
| `app/frontend/src/components/` | Vue 公共组件。 |
| `app/frontend/src/services/` | 前端服务。 |

`app/internal/desktop/`、`app/internal/lolhex/`、`app/internal/tft/` 和 `app/internal/shared/` 是同级目录。Hex 与 TFT 不归入额外的 games 子目录。模块的缓存、持久化数据和临时文件必须通过统一路径服务写入 `app/cache/`，不得在模块源码目录下自行创建运行数据目录。

### 正式环境

正式环境分为发布程序目录和运行时数据目录。发布程序目录包含应用运行所需的主程序、原生运行时和独立辅助程序；运行时数据目录保存本机配置、缓存和日志。两者是不同用途的目录树。

#### 发布程序目录

```text
My-LiveHub/
├── My-LiveHub.exe
├── lxqjs.dll
└── modules/
    └── shared/
        ├── python/
        │   ├── python.exe
        │   ├── pythonw.exe
        │   ├── DLLs/
        │   ├── Lib/site-packages/
        │   └── tcl/
        ├── ocr/
        │   └── runtime/
        │       └── worker.py
        └── screenshot_selector/
            ├── screenshot_selector.py
            ├── shared_selector_launcher.py
            └── shared_selector_worker.py
```

| 目录或文件 | 用途 |
|---|---|
| `My-LiveHub.exe` | 主程序；桌面宿主以及 LCU、LOL Hex、TFT、OCR 等 Go 业务服务编译在其中。 |
| `lxqjs.dll` | 音源脚本使用的 QuickJS-NG 原生运行时。 |
| `modules/shared/python/` | OCR 和截图选择器共用的完整 CPython 3.12.10 运行时，包含标准库、Tk/Tcl、Python 依赖及 ONNX Runtime 原生 DLL/模型；用户无需另装 Python。 |
| `modules/shared/ocr/runtime/worker.py` | Hex 和 TFT 共用的 OCR Worker，由共享 `python.exe` 直接运行。 |
| `modules/shared/screenshot_selector/` | 截图选择器源码及启动器，由共享 `pythonw.exe` 运行；启动器仍通过 Windows `runas` 请求管理员权限。 |

LOL Hex 的模板和静态资源随主程序内嵌发布，不作为外置模块目录打包。Go 业务服务编译进主程序，正式发布包不保留 Go 源码目录。

#### 运行时数据目录

解压版以 EXE 所在目录为数据根目录；安装版以当前用户的 `%APPDATA%/My-LiveHub/` 为数据根目录。以下是两种安装方式使用的相同目录结构：

```text
<数据根目录>/
├── config/
│   └── local/
├── cache/
│   ├── secure/
│   ├── temp/
│   ├── live2d/
│   │   └── models/
│   ├── lolhex/
│   │   └── screenshots/inbox/
│   ├── tft/
│   │   ├── history/
│   │   ├── capture/
│   │   ├── augments/
│   │   │   ├── sets/
│   │   │   ├── icons/
│   │   │   ├── screenshots/
│   │   │   ├── client_version.json
│   │   │   └── recognition-history.json
│   │   └── rank-icons/
│   └── media-resources/
└── logs/
```

| 目录 | 用途 |
|---|---|
| `config/local/` | 本机配置覆盖；默认配置由主程序内嵌资源提供。新增默认配置项必须在启动时自动补入并立即持久化。 |
| `cache/` | 缓存及模块长期数据的统一根目录；LOL Hex、TFT、Live2D 和媒体资源分别使用各自子目录。 |
| `cache/lolhex/` | LOL Hex 卡片状态、海克斯资源、战绩、英雄图标和截图。 |
| `cache/tft/` | TFT 战绩、截图区域、海克斯索引与图标、段位图标。 |
| `cache/secure/` | Cookie、令牌等敏感凭据；Windows 环境使用项目实现的系统保护机制。 |
| `cache/temp/` | 可安全清理的临时工作文件。 |
| `logs/` | 应用统一日志，与 `config/`、`cache/` 同级，不放在 `cache/` 内。 |

解压版的运行时数据目录位于解压后的程序目录中；安装版的运行时数据目录位于用户的 `%APPDATA%/My-LiveHub/`，不与安装程序文件混放。更新应用时应保留运行时数据目录。

### 目录维护规则

- 开发环境和正式环境的共享模块目录分别为 `app/internal/shared/` 与 `modules/shared/`，不能混为同一棵目录。
- 模块需要持久化数据、缓存或临时文件时，必须通过统一路径服务写入对应环境的运行时数据目录，不得在模块源码目录下自行创建运行数据目录。
- 新增目录前必须确认其职责、生命周期和所属环境，不得重新引入已经废弃的目录命名或旧目录兼容实现。
- 目录调整前先确认目录职责和目标结构；实施时同步检查 Go import、Python 调用路径、前端路由与资源引用、Task/CI/Release 脚本、打包校验、ignore 规则和相关文档，不保留已废弃目录的运行时兼容层。

## 配置与安全

配置分为随程序发布的默认配置和本机覆盖配置：

- **开发环境**：默认配置位于 `app/config/default/`，本机覆盖配置位于 `app/config/local/`；运行时可写目录统一位于 `app/` 下，具体目录及职责见上方规范。
- **正式环境**：默认配置由程序内嵌资源提供；本机覆盖配置位于程序运行目录的 `config/local/`，其他运行时可写目录也以程序运行目录为根，并与 `config/` 同级。

安全与数据注意事项：

- 不要将个人配置、Cookie、访问令牌、密钥或其他凭据提交到 Git。
- 分享配置文件或日志前，先移除账号标识、令牌、Cookie 和其他敏感信息。
- 用户导入的音源脚本在受控 QuickJS Runtime 中执行；脚本网络请求由宿主网络能力管理。
- 本地运行数据和个人导入的音源脚本属于用户数据，升级应用时不要误删。
- 仓库根目录 `lx-js/` 保存固定的第三方音源样本，仅用于 QuickJS 兼容性回归测试，不是用户运行数据。

## 开发环境

当前应用工程位于 `app/`。主要开发环境：

- Windows 10/11 x64
- Python 3.12.10（开发环境由启动准备脚本复制到共享运行时目录；正式用户无需安装）
- Go 1.27.x
- Node.js 26.x 与 npm
- Wails v3.0.0
- Microsoft Edge WebView2 Runtime

在 Windows PowerShell 中执行（需要已安装 Go、Node.js、Wails v3 和 [Task](https://taskfile.dev/)）：

```powershell
cd app

# 首次安装前端依赖
task frontend:install

# 启动开发环境（准备共享 CPython/依赖与 QuickJS-NG 运行时、生成 Windows 资源并执行端口预检）
task dev
```

请优先使用 `task dev`，不要绕过项目脚本直接启动 `wails3 dev`。开发启动会显式传入 `dev` 环境参数，前端端口默认为 `8769`；默认配置从 `app/config/default/` 读取，本机覆盖配置从 `app/config/local/` 读取。

## 构建与测试

在 `app/` 目录执行：

```powershell
# 前端类型检查与生产构建
task frontend:build

# Go 测试
task test

# 准备 QuickJS-NG 运行时并构建 Windows 可执行文件
task build
```

项目构建通过 `app/Taskfile.yml` 和 `app/scripts/lxproduction.ps1` 统一准备共享 CPython 运行时、QuickJS-NG 运行时、Windows 应用资源及生产构建标签；日常开发和构建请使用上述 Task 入口，避免绕过必要的准备步骤。

生产 QuickJS-NG 运行时验证需要匹配的原生运行时构建环境；普通 Go 测试不能单独替代生产构建标签下的运行时验证。

共享 Python 运行时在开发环境由 `app/scripts/prepare-shared-python.ps1` 生成到 `app/internal/shared/python/`，正式环境由 Release 工作流生成到 `modules/shared/python/`；两者均使用 Python 3.12.10 和相同的依赖清单。OCR 与截图选择器直接运行 Python 源码，不再生成或携带 PyInstaller EXE、`dist/` 或 `_internal/`。正式包的 Python 运行时包含 Tk/Tcl、ONNX Runtime 原生库和 OCR 模型；截图选择器仍由 Python 启动器通过 `ShellExecuteW(runas)` 提权。

### 持续集成

CI 工作流位于 `.github/workflows/desktop-validation.yml`。当前验证范围包括：

- 共享 CPython 运行时、Tk/Tcl、OCR 模型及原生依赖检查；
- 通过随包 Python 实际启动 OCR Worker，验证健康检查和正常关闭；
- 共享 F1 截图选择器 Python 脚本及管理员提权启动器测试；
- 前端 TypeScript 类型检查与 Vite 生产构建；
- Go 测试；
- QuickJS-NG 生产运行时构建和生产标签测试；
- 脚本搜索、播放资源和歌词相关集成验证；
- HTMLAudio 浏览器播放及歌词行为测试；
- Windows 应用资源嵌入与可执行文件构建。

外部平台服务和真实直播环境可能受账号、网络及上游服务影响。CI 自动化通过不等于所有第三方平台在任意用户环境下始终可用。

## 项目文档

- [Live2D Runtime 第三方声明](app/frontend/public/live2d-runtime/THIRD-PARTY-NOTICES.md)。

## 开发约定

- 日常开发在当前任务指定的工作分支进行；稳定版本按项目发布流程从已验收代码发布。
- 修改前检查当前实现和调用关系，尽量保持修改范围清晰，并补充必要的回归测试。
- 区分已实现功能、外部依赖能力和规划事项，不将设计意图描述为已交付行为。
- 涉及平台、播放器或 OBS 的变更，应区分代码实现、自动化测试与真实环境验证。
- 不提交本机配置、运行缓存、个人导入音源脚本或任何敏感凭据；`lx-js/` 中的固定样本属于测试夹具。
