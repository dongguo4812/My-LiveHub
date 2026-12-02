# My-LiveHub 应用工程

本目录是 My-LiveHub 正式 Windows 桌面客户端工程。项目整体介绍、功能概览、仓库结构和开发流程请先阅读仓库根目录的 [README.md](../README.md)。

## 技术栈

- Wails v3 + Go
- Vue 3 + TypeScript + Vite
- Element Plus
- Vue Router

## 开发环境

需要 Windows 10/11 x64、Go 1.27.x、Node.js 26.x/npm、Wails v3.1.0、Task 及 WebView2 Runtime。

首次安装前端依赖：

```powershell
npm --prefix frontend install
```

启动桌面开发环境（推荐）：

```powershell
task dev
```

`task dev` 会通过 `scripts/lxproduction.ps1` 准备 QuickJS-NG 运行时、生成 Windows 应用资源、执行端口预检并生成前端绑定，然后以 `dev` 环境参数启动 Wails。不要直接使用 `wails3 dev` 绕过这些准备步骤。默认配置从 `config/default/` 读取，本机覆盖配置从 `config/local/` 读取。

## 测试与构建

```powershell
# 前端构建
task frontend:build

# Go 测试
task test

# 准备 QuickJS-NG 运行时并构建 Windows 可执行文件
task build
```

生产构建应使用 `task build`，该任务会设置 `lxproduction` 构建标签并准备兼容的 QuickJS-NG 原生运行时。

## 配置路径

- 开发环境：默认配置 `config/default/`；本机覆盖配置 `config/local/`。可写数据统一位于应用工作区：配置 `config/local/`、可重建缓存 `cache/`、日志 `logs/`、长期数据 `data/`、临时文件 `temp/`、DPAPI 凭据 `secure/`。Hex、TFT、Live2D、音乐及共享截图选择器按此分类使用对应目录。
- 正式环境：默认配置从程序内嵌资源读取；配置位于程序所在目录的 `config/local/`。日志、缓存和登录凭据分别位于程序目录下的 `logs/`、`cache/` 和 `secure/`。

## 目录结构约定

源码模块和程序模块分别说明，避免把 Go 源码包、Python Worker 与前端页面混在同一层级。

### 源码模块目录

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

```text
app/internal/games/
├── lolhex/                       # LOL Hex Go 业务模块
├── tft/                          # TFT Go 业务模块
├── lcu/                          # LCU Go 服务
├── ocr/                          # OCR Go 服务
│   └── runtime/
│       └── worker.py             # OCR Python Worker
└── shared/
    └── screenshot_selector/      # 共享截图选择器 Python 程序
```

- `app/internal/games/` 是游戏相关模块的统一归属目录。
- `lcu/`、`ocr/` 中的 Go 代码由桌面应用宿主管理；OCR Python Worker 位于 `ocr/runtime/worker.py`。
- `shared/` 位于 `app/internal/games/` 下，截图选择器位于 `app/internal/games/shared/screenshot_selector/`。
- 所有 Vue 页面统一位于 `app/frontend/src/views/`；公共组件和前端服务分别位于 `components/`、`services/`。
- 目录树按当前仓库实际结构列出；调整目录时必须同步更新代码引用、启动调用、构建脚本、发布打包和文档。

正式运行不依赖源码目录。不要将个人配置、Cookie、令牌或密钥提交到 Git。
