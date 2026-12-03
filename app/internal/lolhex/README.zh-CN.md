# LOL Hex Go 内置模块

LOL Hex 的业务运行时由 Go 接管。此目录只保留 Hex 业务源码、页面模板和样式；运行数据统一写入应用数据根目录下的 `cache/lolhex/`，不在源码目录内创建数据目录。

## 页面入口

| 页面 | Go 本地服务路径 |
|---|---|
| 管理页 | `/` |
| 海克斯展示页 | `/display` |
| 战绩条 | `/bar` |

页面模板保留在 `templates/`，样式保留在 `static/`。Go 服务沿用原页面行为。

## 共享服务

- LCU、OCR 和 F1 截图选择器均由主程序统一管理。
- F1 截图选择器由 `app/internal/shared/screenshot_selector/` 提供，Hex 和 TFT 共用同一实现，不由 Hex 单独启动或维护。
- 框选中再次按 F1 取消；不绑定 ESC。
- Go 模块停止时释放共享服务租约。

## Go 运行结构

- 模块生命周期和服务绑定：`service.go`、`lol_hex_module.go`
- Go HTTP/API 和运行时：`http.go`、`runtime.go`
- 截图识别与卡片：`recognition.go`、`matcher.go`、`cards.go`
- 海克斯数据源和图标：`assets.go`
- 战绩、批次和战绩条：`match_history.go`、`match_service.go`
- 英雄头像缓存：`champion_icons.go`

## 数据和配置

开发环境数据根目录为 `app/`；正式环境数据根目录为解压版程序目录或安装版的 `%APPDATA%/My-LiveHub/`。LOL Hex 使用统一缓存目录：

```text
cache/lolhex/
  state.json
  client_version.json
  hex_assets.json
  hex_icon_sources.json
  hex_icons/
  bar_accounts/
  bar_active_account.json
  bar_champion_icons/
  screenshots/inbox/
```

LOL Hex 的本机配置保存在 `config/local/lol_hex_display.json` 和 `config/local/lol_hex_bar.json`。截图默认保存在 `cache/lolhex/screenshots/inbox/`；用户配置的绝对路径仍按配置使用。日志由主程序统一写入同级 `logs/`。

不再保留旧的 `data/`、`imports/` 或源码目录内运行数据，也不执行旧目录迁移。