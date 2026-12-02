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
- `My-LiveHub-windows-amd64.exe`：供应用内更新器使用的 Windows 更新程序。
- `SHA256SUMS`：发行文件校验和。

应用内更新器可从系统托盘菜单的“检查更新”入口启动，检查 GitHub 最新正式版、展示版本说明和下载进度，并通过 `SHA256SUMS` 校验更新文件。更新完成后按提示重启应用以完成替换。

正式版可写数据保存在 EXE 所在目录：

| 数据 | 路径 |
|---|---|
| 本机配置 | `config/local/` |
| 缓存 | `cache/` |
| 日志 | `logs/` |
| 登录凭据 | `secure/` |

更新或手动替换程序时，请保留上述运行数据目录。卸载安装版也会保留用户数据目录；如需彻底清除数据，请在确认备份后自行处理对应目录。

## 目录结构与运行路径规范

开发环境和正式环境遵循同一套目录职责规范，区别仅在于运行数据根目录。所有运行时可写目录必须位于同一层级，禁止将 `config/` 或 `logs/` 放进 `cache/`，也禁止将模块运行数据写入源码目录。

| 用途 | 开发环境 | 正式环境 |
|---|---|---|
| 默认配置 | `app/config/default/`（随源码维护） | Go 内嵌默认资源 |
| 本机覆盖配置 | `app/config/local/` | 程序运行目录 `config/local/` |
| 缓存 | `app/cache/` | 程序运行目录 `cache/` |
| 日志 | `app/logs/` | 程序运行目录 `logs/` |
| 长期业务数据 | `app/data/` | 程序运行目录 `data/` |
| 临时文件 | `app/temp/` | 程序运行目录 `temp/` |
| 敏感凭据 | `app/secure/` | 程序运行目录 `secure/` |

目录职责：

- `config/`：本机配置覆盖；默认配置由源码或内嵌资源提供。新增默认配置项必须在启动时补入本机配置并立即持久化，不要求用户手动保存。
- `cache/`：可重新生成的数据，例如图片、临时下载资源和计算缓存；不得存放配置、日志或唯一业务数据。
- `logs/`：应用统一日志。所有内置模块共用主程序日志系统，不按模块拆分独立日志文件或日志目录。
- `data/`：不能简单重建的长期业务数据。
- `temp/`：可安全清理的临时工作文件。
- `secure/`：Cookie、令牌等敏感凭据；Windows 环境使用项目实现的系统保护机制。

模块源码与运行目录必须区分：

- **Go 业务层**：Go 源码统一位于 `app/internal/`，按职责组织桌面基础设施、业务服务和游戏模块；游戏相关模块统一归入 `app/internal/games/`。业务源码目录不存放 Vue 页面或前端样式资源。
- **前端表现层**：所有应用内页面统一由 `app/frontend/` 管理。Vue 页面放在 `app/frontend/src/views/`，可复用 UI 放在 `app/frontend/src/components/`，前端服务与 API 调用封装放在 `app/frontend/src/services/`。按业务领域组织文件时，也必须遵循前端自身的目录层级，不得把页面资源放回 `app/internal/<模块>/`。
- **前后端边界**：前端页面通过 Wails 绑定或明确的本地 API 调用 Go 业务服务；页面路由、页面生命周期和 UI 状态由前端管理，业务规则和数据处理由 Go 服务管理。不得为内置业务模块另建一套独立 HTML 页面、静态资源目录或 iframe 管理界面来绕开统一前端。
- **程序模块**：游戏相关程序模块统一位于 `app/internal/games/`。Go 服务代码、Python Worker 和共享 Python 工具按模块职责放在各自子目录；不另行臆造仓库根目录 `modules/`。
- 模块需要持久化数据、缓存或日志时，必须通过统一路径服务写入上述对应目录，不得在模块源码目录下自行创建 `data/`、`cache/`、`logs/` 等运行目录。
- 新增目录前必须先确认其职责、生命周期和所属根路径；不得为兼容旧目录而保留双路径、fallback 或重复存储实现。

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
- Go 1.27.x
- Node.js 26.x 与 npm
- Wails v3.0.0
- Microsoft Edge WebView2 Runtime

在 Windows PowerShell 中执行（需要已安装 Go、Node.js、Wails v3 和 [Task](https://taskfile.dev/)）：

```powershell
cd app

# 首次安装前端依赖
task frontend:install

# 启动开发环境（自动准备 QuickJS-NG 运行时、生成 Windows 资源并执行端口预检）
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

项目构建通过 `app/Taskfile.yml` 和 `app/scripts/lxproduction.ps1` 统一准备 QuickJS-NG 运行时、Windows 应用资源及生产构建标签；日常开发和构建请使用上述 Task 入口，避免绕过必要的准备步骤。

生产 QuickJS-NG 运行时验证需要匹配的原生运行时构建环境；普通 Go 测试不能单独替代生产构建标签下的运行时验证。

### 持续集成

CI 工作流位于 `.github/workflows/desktop-validation.yml`。当前验证范围包括：

- 共享 F1 截图选择器与 OCR Worker 的 Python 脚本检查；
- 前端 TypeScript 类型检查与 Vite 生产构建；
- Go 测试；
- QuickJS-NG 生产运行时构建和生产标签测试；
- 脚本搜索、播放资源和歌词相关集成验证；
- HTMLAudio 浏览器播放及歌词行为测试；
- Windows 应用资源嵌入与可执行文件构建。

外部平台服务和真实直播环境可能受账号、网络及上游服务影响。CI 自动化通过不等于所有第三方平台在任意用户环境下始终可用。

## 仓库结构


### 源码模块目录

Go 源码统一位于 `app/internal/`，按基础设施和业务职责组织；Vue 前端统一位于 `app/frontend/`。

```text
app/
├── internal/
│   ├── desktop/
│   ├── config/
│   ├── core/
│   ├── danmaku/
│   ├── events/
│   ├── games/
│   ├── logging/
│   ├── media/
│   ├── music/
│   ├── platform/
│   ├── singleinstance/
│   ├── storage/
│   └── voice/
└── frontend/
    └── src/
        ├── views/
        ├── components/
        └── services/
```

### 程序模块目录

游戏相关模块统一放在 `app/internal/games/`，Go 业务模块与需要独立执行的辅助程序按职责归入各自子目录：

```text
app/internal/games/
├── lolhex/                       # LOL Hex Go 业务模块
├── tft/                          # TFT Go 业务模块
├── lcu/                          # LCU 连接与游戏状态服务（Go）
├── ocr/                          # OCR 服务（Go）
│   └── runtime/
│       └── worker.py             # OCR Python Worker
└── shared/
    └── screenshot_selector/      # 共享截图选择器 Python 程序
```

目录职责：
- `app/internal/games/lolhex/`、`app/internal/games/tft/`：各自的 Go 游戏业务模块；
- `app/internal/games/lcu/`：LCU 发现、进程与对局状态相关 Go 服务；
- `app/internal/games/ocr/`：Go 侧 OCR 服务；`runtime/` 中包含独立执行的 Python Worker；
- `app/internal/games/shared/`：游戏模块共用的程序与资源；截图选择器位于其 `screenshot_selector/` 子目录；
- `app/frontend/src/views/`：所有 Vue 页面；公共组件和服务分别位于 `components/`、`services/`。

这里的“源码模块目录”描述 Go 与前端源码的组织层级；“程序模块目录”描述游戏业务及其辅助运行程序的归属。两者都以仓库实际路径为准，不把 Python Worker 或截图选择器错误地放到仓库根目录的 `modules/shared/`。

## 项目文档

- [总体架构](docs/ARCHITECTURE.md)：项目定位、模块边界、服务生命周期、音乐与 QuickJS 运行时架构。
- [应用工程说明](app/README.md)：应用工程开发环境、构建和配置路径。
- [Live2D Runtime 第三方声明](app/frontend/public/live2d-runtime/THIRD-PARTY-NOTICES.md)。

## 开发约定

- 日常开发在当前任务指定的工作分支进行；稳定版本按项目发布流程从已验收代码发布。
- 修改前检查当前实现和调用关系，尽量保持修改范围清晰，并补充必要的回归测试。
- 区分已实现功能、外部依赖能力和规划事项，不将设计意图描述为已交付行为。
- 涉及平台、播放器或 OBS 的变更，应区分代码实现、自动化测试与真实环境验证。
- 不提交本机配置、运行缓存、个人导入音源脚本或任何敏感凭据；`lx-js/` 中的固定样本属于测试夹具。
