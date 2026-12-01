# LOL Hex Go 内置模块

LOL Hex 的业务运行时已由 Go 接管，作为 My-LiveHub 内置模块运行；不再启动独立 Python 主程序。旧 Python 业务实现暂时保留，仅用于迁移对照，不参与 Go 模块的战绩、海克斯识别和 HTTP 服务流程。

## 页面入口

| 页面 | Go 本地服务路径 |
|---|---|
| 管理页 | `/` |
| 海克斯展示页 | `/display` |
| 战绩条 | `/bar` |

主程序的 LOL Hex 管理视图会将本地服务根路径嵌入 iframe；OBS 浏览器源使用同一服务的 `/display` 或 `/bar`。

Go 服务默认只监听本机 `127.0.0.1:8767`，保留原管理页、OBS 展示页和战绩条所需的 API 路径。

## 共享服务约束

- LCU：使用主程序唯一的共享 LCU 服务和 Gameflow 事件；组队人数直接读取共享状态，不在 Hex 内重复查询大厅或轮询独立客户端。
- OCR：全程调用主程序共享 OCR 服务，不创建 RapidOCR 引擎、不启动 Hex 专属 OCR Worker。
- F1 截图：复用主程序共享截图选择器，不重复注册热键。框选中再次按 F1 取消；不绑定 ESC。
- 模块停止时先停止 Go 识别、战绩和 HTTP 任务，再释放共享服务租约。

共享服务实现位于 `app/internal/games/lcu/`、`app/internal/games/ocr/` 和 `app/internal/games/shared/`。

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

默认配置由主程序配置系统提供；本机配置仍由主程序写入本地配置目录。新字段在启动时补齐并立即写回。Hex 的 Go 服务强制绑定回环地址，不向局域网开放。

## 兼容和迁移

旧 Python 运行组件与历史文件暂不删除。Go 运行时直接读取原数据目录和 JSON 结构；只有在 Go 功能、页面、共享服务生命周期和自动化测试全部通过后，才会清理不再使用的 Python 业务入口。共享 F1 截图选择器仍由主程序统一管理，不能由 Hex 自行启动第二份选择器或 OCR Worker。
