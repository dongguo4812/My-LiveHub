# LOL Hex Go 内置模块

LOL Hex 的业务运行时已由 Go 接管。旧 Python Flask 后端、Python 战绩条和独立业务启动入口不再参与运行；管理页、海克斯展示页和战绩条继续使用原有页面文件与 Go API。

## 页面入口

| 页面 | Go 本地服务路径 |
|---|---|
| 管理页 | `/` |
| 海克斯展示页 | `/display` |
| 战绩条 | `/bar` |

页面模板保留在 `templates/`，样式保留在 `static/`。Go 服务沿用原页面行为和数据目录。

## 共享服务约束

- LCU：使用主程序唯一的共享 LCU 服务和 Gameflow 事件。
- OCR：全程调用主程序共享 OCR 服务，不创建 Hex 专属 OCR 引擎或 Worker。
- F1 截图：使用独立的共享截图选择器进程，不导入旧 Hex Flask 后端，不重复注册热键。框选中再次按 F1 取消；不绑定 ESC。
- 截图选择器通过独立入口 `shared_selector_launcher.py` 启动，运行实现位于 `shared_selector_worker.py` 和 `screenshot_selector.py`。
- Go 模块停止时先停止识别、战绩和 HTTP 任务，再释放共享服务租约。

共享服务实现位于 `app/internal/games/lcu/`、`app/internal/games/ocr/` 和 `app/internal/games/shared/`。

## 共享截图选择器构建

在本目录运行 `build.bat`，只构建共享截图选择器：

```text
dist/lol_hex_display/lol_hex_screenshot_selector.exe
```

构建不再打包 Flask、RapidOCR、旧战绩条或旧管理后端。依赖见 `requirements.txt`。

## Go 运行结构

- 模块生命周期和服务绑定：`app/internal/games/lolhex/service.go`、`lol_hex_module.go`
- Go HTTP/API 和运行时：`http.go`、`runtime.go`
- 截图识别与卡片：`recognition.go`、`matcher.go`、`cards.go`
- 海克斯数据源和图标：`assets.go`
- 战绩、批次和战绩条：`match_history.go`、`match_service.go`
- 英雄头像缓存：`champion_icons.go`

## 数据和配置

沿用旧数据结构和目录，避免丢失已有卡片、截图、海克斯索引和战绩缓存：

```text
data/
  state.json
  hex_assets.json
  hex_icon_sources.json
  hex_icons/
  bar_config.json
  bar_accounts/{puuid}.json
  bar_active_account.json
  bar_champion_icons/
screenshots/inbox/
```

默认配置由主程序配置系统提供；本机配置仍由主程序写入本地配置目录。Go 服务强制绑定回环地址，不向局域网开放。

## 迁移边界

共享截图选择器仍是主程序共享基础服务，不能删除或由 Hex 自行启动第二份。其 Python 启动入口已与旧业务后端解耦；旧 Python 业务后端和战绩实现不再参与构建或运行。页面模板、样式和历史数据资源继续保留。
