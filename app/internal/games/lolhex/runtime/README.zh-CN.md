# LOL Hex Go 内置模块

LOL Hex 的业务运行时由 Go 接管。此目录只保留 Hex 自己的页面模板、样式和本地运行数据；共享 F1 截图选择器已迁移到 `app/internal/games/shared/screenshot_selector/`，不再在本目录存放或构建共享 Python 程序。

## 页面入口

| 页面 | Go 本地服务路径 |
|---|---|
| 管理页 | `/` |
| 海克斯展示页 | `/display` |
| 战绩条 | `/bar` |

页面模板保留在 `templates/`，样式保留在 `static/`。Go 服务沿用原页面行为和数据目录。

## 共享服务

- LCU、OCR 和 F1 截图选择器均由主程序统一管理。
- F1 截图选择器由 `app/internal/games/shared/screenshot_selector/` 提供，Hex 和 TFT 共用同一实现，不由 Hex 单独启动或维护。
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

旧 Python Flask 后端、Python 战绩条和 Hex 专属业务启动入口不再参与运行。共享截图选择器不属于 LOL Hex，其源码、依赖、测试和构建入口统一维护在共享目录。
