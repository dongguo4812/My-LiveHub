# MV 模块开发计划

> 状态：源码架构审查完成；API 与媒体播放实测尚未完成；暂不开始业务编码。  
> 开发分支：`feature/mv`  
> 审查基准：`e0c1836f6ecd462b92e9187812cce2c154cface6`

## 1. 目标与边界

新增独立的网易云 MV 功能模块，提供 MV 搜索、列表浏览、详情、播放资源解析、清晰度选择和视频播放。

必须满足：

- MV 是独立业务模块，能够在「功能模块」中单独启动、停止和重新启动。
- MV 不依赖音乐模块的歌曲模型、播放队列、HTMLAudio 引擎或音乐媒体代理。
- MV 不依赖 B 站点播队列、B 站 WebView 播放器或 B 站登录状态。
- 仅复用经审查确认的通用基础设施；不得为了 MV 改造而破坏音乐或 B 站现有行为。
- 首版只实现经需求确认的 MV 核心功能，不顺带扩展歌曲播放、B 站视频或其他媒体业务。

## 2. 已审查的现有架构

### 2.1 后端

- Go/Wails 服务在 `app/main.go` 实例化，并通过 `application.NewService(...)` 注册。
- 业务模块通过 `core.ModuleManager` 注册，模块实现 `Start(context.Context)` 和 `Stop(context.Context)`。
- `ManualStartModule` 可让模块在应用启动时保持停止状态，供用户手动启动。
- `CoreService.StartModule/StopModule` 已向前端暴露模块控制能力。
- 音乐和 B 站视频的 Wails 服务均位于 `app/internal/desktop/`，其模块分别为 `music_module.go`、`video_module.go`。

### 2.2 前端

- 路由统一在 `app/frontend/src/router.ts`。
- 侧边栏分组在 `app/frontend/src/App.vue`。
- 模块控制卡片及说明在 `app/frontend/src/views/ModulesView.vue`。
- 模块状态通过 `app/frontend/src/services/coreStatus.ts` 同步。
- 业务页面放在 `app/frontend/src/views/`；前端组件和服务分别放在现有的 `components/`、`services/`，当前项目并没有按业务模块建立前端子目录的惯例。

### 2.3 媒体播放边界

- `app/internal/desktop/html_audio_engine.go`、`html_audio_wails.go` 和前端 `services/htmlAudio.ts` 属于音乐 HTMLAudio 链路，不复用为 MV 播放器。
- `VideoQueueService` 和 `BilibiliWebViewService` 是 B 站点播专属实现，不复用为 MV 播放器。
- `app/internal/desktop/media_proxy.go` 目前直接持有 `music.PlaybackResource`，虽然具备 Range、HEAD、CORS、重定向及公网地址校验能力，但并非通用媒体代理，不能直接把 MV 资源塞进该类型。
- `app/internal/media/resource/catalog.go` 是本地媒体资源目录，不是视频播放代理。
- 当前前端依赖中没有 HLS.js 或 Video.js。参考播放器直接使用原生 HTML5 `<video>`，但 My-LiveHub 的 WebView2 实际播放能力仍需用真实媒体验证。

## 3. 参考项目和 API 契约

参考项目： [AlgerMusicPlayer](https://github.com/algerkong/AlgerMusicPlayer)

已审查文件：

- `src/main/server.ts`
- `src/main/index.ts`
- `src/renderer/utils/request.ts`
- `src/renderer/api/search.ts`
- `src/renderer/api/mv.ts`
- `src/renderer/views/mv/index.vue`
- `src/renderer/components/MvPlayer.vue`
- `src/renderer/types/mv.ts`
- `package.json`

确认的参考实现：

- npm 依赖声明为 `netease-cloud-music-api-alger@^4.32.0`。
- Electron 主进程调用包的 `server.serveNcmApi({ port, host: '127.0.0.1' })` 启动本机 API 服务；默认端口为 30488，端口被占用时尝试后续端口并保存实际端口。
- MV 搜索使用 `/cloudsearch`，参数包含 `keywords`、`type=1004`、分页参数。
- MV 详情使用 `/mv/detail?mvid=...`。
- MV 播放地址使用 `/mv/url?id=...`。
- MV 分类列表使用 `/mv/all`，参考项目的全部和排行榜入口都请求该路径。
- MV 播放器使用原生 `<video>`，从播放地址接口取得 URL 后赋给 `video.src`。

注意：以上是参考项目源码确认的调用方式，不等于已经验证了当前上游 API 的实时可用性。源码注释中的 URL、码率和过期时间样例不能作为实测结论。

## 4. 关键架构决策

### 4.1 网易云 API 运行方式——首个技术验证门槛

My-LiveHub 是 Go/Wails 应用，不能像 Electron 项目那样直接在 Go 进程中 `require('netease-cloud-music-api-alger/server')`。

当前发布流程只打包 Go 主程序、QuickJS DLL 和 Python 运行时；Node.js 目前仅用于前端构建，发布包没有 Node.js 运行时，也没有 npm API 服务依赖。

因此不能直接照搬 AlgerMusicPlayer 的启动代码。先做最小可运行验证，再在以下方案中确定：

1. **优先验证：Node API sidecar。** 将 API 包作为独立本地服务，由 Go MV 模块负责启动、等待就绪、监控退出和停止。只监听 loopback；正式发布时必须将匹配版本的 Node 运行时及锁定的 npm 生产依赖一起纳入安装包和便携包。
2. **备选：Go 原生 API 客户端。** 只有在 Node sidecar 的体积、部署或进程管理不可接受时才评估。必须先确认网易云请求加密、匿名 token 初始化、接口参数和错误处理的实现成本，不得只写一个未经验证的普通 HTTP 请求就认为替代完成。

验证需要记录：包的准确版本和入口、服务启动/停止行为、匿名 token 初始化要求、端口选择、健康检查方式、搜索/详情/播放接口的真实响应，以及 Windows 发布包的运行时可用性。不得依赖用户机器上恰好安装的全局 Node.js。

### 4.2 视频播放和媒体代理

1. 首先用原生 HTML5 `<video>` 直接播放真实解析出的媒体 URL。
2. 实测媒体容器、视频/音频编码、响应 MIME、HTTP Range/206、重定向、CORS、Referer/User-Agent 要求和 WebView2 播放结果。
3. 如果直连可稳定播放，不引入代理。
4. 如果必须代理，先明确需要代理解决的是请求头、CORS、Range 还是 URL 隐藏，再设计 MV 资源结构。
5. 不把 MV URL 包装成 `music.PlaybackResource`。如确实存在多个业务都需要的公共能力，再单独评估抽取中立的媒体资源类型和代理；抽取必须有音乐代理回归测试。若只有 MV 需要，则保留 MV 独立实现，避免无必要重构。

### 4.3 URL 生命周期

- 解析响应中的 `expi`、`url`、`r`、`size`、`code` 等字段，不能假设所有清晰度都存在。
- 确认 URL 过期后，重新请求播放地址的策略和失败边界。
- MV 切换时防止旧请求晚返回并覆盖新 MV 的 URL。
- 清晰度切换时重新解析资源，并确保旧媒体停止加载。

## 5. 目标代码组织

以下是完成验证后采用的目标边界；最终文件名和拆分以第一阶段 POC 结果为准，不提前创建空壳文件。

### Go

- `app/internal/mv/`：MV 领域数据结构、API 客户端/协议适配和资源解析逻辑。不得导入 `app/internal/music` 或 B 站业务包。
- `app/internal/desktop/mv_service.go`：Wails 服务入口，承接前端调用、状态和业务编排。
- `app/internal/desktop/mv_module.go`：独立模块生命周期；默认手动启动，Stop 时停止播放并清理模块资源。
- `app/main.go`：创建 MV 服务、注册模块、注册 Wails service、连接事件/状态推送及应用退出清理。
- 如 POC 证明需要 Node sidecar，再按现有发布结构增加受控的运行时目录和启动脚本；不能假设发布包自带 Node。

### 前端

- `app/frontend/src/views/MVView.vue`：MV 首页，负责搜索、推荐、最新 MV、排行榜和结果列表；点击 MV 直接进入播放视图，不设置独立详情页。
- `app/frontend/src/views/MVFavoritesView.vue`：我的收藏页；按登录状态展示本地收藏或网易云远程收藏。
- `app/frontend/src/components/MVPlayer.vue`：独立播放视图/播放器组件，使用 HTMLVideoElement，不复用音乐 Audio 单例或 B 站 WebView；关闭后返回来源页面并保留列表状态。
- `app/frontend/src/services/mv.ts`：封装生成的 Wails bindings 和 MV 页面所需状态/事件。
- `app/frontend/src/router.ts`：增加 MV 首页、收藏页及非导航式播放视图路由。
- `app/frontend/src/App.vue`：增加 MV 首页和我的收藏两个侧边栏入口。
- `app/frontend/src/views/ModulesView.vue`：增加 MV 模块名称、说明和启动/停止控制。
- 通过 Wails 生成 bindings，不手工维护生成文件。

## 6. 分阶段开发与验收

### 阶段 0：API 与媒体 POC（编码前必须通过）

- [ ] 锁定 `netease-cloud-music-api-alger` 准确版本和依赖完整性，核实服务入口源码。
- [ ] 在 Windows 环境验证 API 服务启动、loopback 监听、就绪检测、停止和重启。
- [ ] 搜索至少多个关键词，记录真实响应字段、分页和空结果/错误响应。
- [ ] 详情接口验证封面、艺术家、时长、视频列表和可用分辨率。
- [ ] 播放地址接口验证不同清晰度，记录 `url/r/size/code/expi`，确认缺失字段和错误码。
- [ ] 对同一播放 URL 做立即请求和延迟复测，验证过期行为；不能仅依据 `expi` 字段猜测。
- [ ] 对封面 URL 做 HTTP 可访问性验证。
- [ ] 对播放 URL 做 HEAD、GET、Range 请求，记录状态码、MIME、Content-Length、Content-Range、Accept-Ranges 和重定向链。
- [ ] 在 My-LiveHub 使用的 Windows WebView2 中验证真实视频播放、拖动进度和音量控制。
- [ ] 确认媒体是否需要 HLS 支持或额外请求头；没有实测依据不引入 HLS.js。
- [ ] 评估 Node sidecar 的发布体积、运行时打包和进程清理成本，确定最终 API 运行方案。

**阶段 0 的输出物：** API 响应样例（脱敏）、接口字段表、媒体响应头记录、播放验证记录、API 运行方案决策。阶段 0 未通过不得进入业务功能实现。

### 阶段 1：后端领域和服务

- [ ] 定义独立 MV 类型：搜索项、详情、视频清晰度、播放资源和播放状态。
- [ ] 实现搜索、详情、播放地址解析和输入校验。
- [ ] 明确超时、取消、错误归一化和 URL 过期重解析策略。
- [ ] 如果采用 sidecar，实现启动、端口分配、就绪检测、崩溃检测、停止和进程回收。
- [ ] 如果需要代理，实现与音乐模型无关的 MV 媒体资源处理，并覆盖 Range/HEAD/重定向/SSRF 等安全边界。
- [ ] 实现 MV 服务的状态推送；避免无必要的高频轮询。
- [ ] 实现独立 MV Module，支持重复 Start/Stop、启动失败清理和应用退出清理。
- [ ] 在 `main.go` 注册模块和 Wails service，确认服务注册顺序和退出时资源释放。

### 阶段 2：前端页面和播放器

- [ ] 增加 MV 路由和侧边栏入口。
- [ ] 增加模块管理卡片，模块停止时页面明确显示不可用状态。
- [ ] 实现搜索输入、加载状态、分页/加载更多、空结果和错误提示。
- [ ] 实现 MV 结果列表、封面、名称、艺术家和时长展示；首页点击 MV 直接播放，不开发独立详情页。
- [ ] 实现独立 HTML5 视频播放器：播放/暂停、进度拖动、音量、静音、全屏、播放错误和缓冲状态。
- [ ] 实现 MV 切换、连续播放（如纳入首版需求）、清晰度切换和关闭播放器；关闭后返回来源页并保留搜索词、列表滚动位置及收藏页状态。
- [ ] 实现我的收藏页：未登录读取本地收藏，登录后读取网易云远程收藏；退出登录切回本地收藏。
- [ ] 使用请求序号或取消机制防止旧搜索/旧播放地址覆盖新状态。
- [ ] 停止模块时停止视频、释放媒体源并清除页面播放状态。

### 阶段 3：自动化测试与回归

- [ ] API 客户端测试：参数映射、响应解码、空数据、错误码、超时和取消。
- [ ] URL 解析测试：清晰度缺失、URL 为空、过期时间缺失/异常、错误码和无效 URL。
- [ ] 媒体代理测试（仅在采用代理时）：Range、206、HEAD、CORS、重定向、超时、SSRF 和过期 token。
- [ ] 模块生命周期测试：未启动调用、Start、重复 Start、Stop、重复 Stop、Stop 后 Start、启动失败清理。
- [ ] 播放器状态测试：MV 连续切换、清晰度切换、旧请求晚返回、播放失败、URL 过期和关闭释放。
- [ ] 回归音乐模块：原有 HTMLAudio 播放、音乐代理、歌曲资源刷新不受影响。
- [ ] 回归 B 站点播：队列、WebView 播放和模块生命周期不受影响。

### 阶段 4：CI 与 Windows 发布验证

- [ ] Wails bindings 生成。
- [ ] 前端 `npm run build`。
- [ ] Go `go test ./...`。
- [ ] Windows 正式构建。
- [ ] 如果使用 Node sidecar：CI 验证 Node 运行时、API 包和依赖被正确打入最终目录，且不依赖系统 Node。
- [ ] 安装包、便携包和独立 ZIP 均进行启动、搜索、播放、停止、重启和退出测试。
- [ ] 验证应用退出后没有残留 Node/API 子进程。
- [ ] 完成 CI 后再进行本地验收和合并。

## 7. 必测场景清单

- 搜索成功、无结果、网络错误、超时、连续快速搜索。
- MV 列表字段缺失、封面不可访问。
- 不同清晰度可用、某清晰度不可用、切换清晰度失败。
- 播放地址为空、错误码、URL 已过期、播放中 URL 失效。
- MP4/其他实际返回格式、Range 不支持、上游拒绝请求头、重定向。
- 连续切换 MV、旧请求覆盖竞态、自动播放被拒绝。
- 模块停止时正在播放、停止时正在解析、启动失败后重试。
- 模块停止后再启动、应用正常退出、异常退出后不遗留子进程。
- 音乐模块和 B 站点播模块分别运行时，MV 启停和播放互不干扰。

## 8. 当前未完成事项与进入开发条件

当前已完成静态源码审查，但本轮环境没有在用户 Windows 工作目录中运行 npm API 服务或 WebView2，因此没有真实 API 响应、媒体响应头和实际播放结果。不得将参考项目的接口调用代码或类型注释当作这些测试的替代品。

进入阶段 1 前必须先完成阶段 0，并把实际验证记录补充到本计划。若阶段 0 证明 API 包无法稳定启动、媒体不可播放或 Node sidecar 无法合理打包，应先调整技术方案，再开始业务编码。

## 9. 登录与收藏数据源（已确认需求）

MV 模块提供独立的网易云音乐登录入口。登录状态仅用于 MV 业务，不复用音乐模块账号状态或 B 站登录状态。首选二维码扫码登录，登录凭据需安全持久化，不得明文写入日志或硬编码。

收藏列表采用本地与网易云远程双数据源，严格隔离：

- **未登录：** 展示 My-LiveHub 本地收藏列表；允许添加和取消本地收藏。
- **已登录：** 展示当前网易云账号的远程收藏列表；收藏和取消收藏操作网易云账号。
- **退出登录：** 清除/失效化网易云登录凭据并切回本地收藏列表；不得删除、清空或覆盖任何本地收藏。
- **数据隔离：** 本地收藏和远程收藏分别存储、分别操作，不因登录、退出登录或账号切换而互相覆盖。
- **不自动同步：** 登录时不自动将本地收藏上传到网易云；退出登录时也不把远程收藏导入本地。未来如需同步，必须作为单独的显式用户操作，并在执行前展示影响范围、取得确认。
- **登录失效：** 远程收藏请求遇到登录过期或未授权时，明确提示重新登录；不得悄悄把远程收藏写入本地，也不得清除本地收藏。
- **账号切换：** 远程收藏始终对应当前登录账号；切换账号后不得把上一个账号的远程列表误显示为新账号收藏。

验收要求：

- [ ] 未登录时可新增、取消本地收藏；重启应用后仍保留。
- [ ] 登录成功后切换显示网易云远程收藏列表，本地收藏内容及数量保持不变。
- [ ] 已登录时收藏/取消收藏只影响网易云远程收藏。
- [ ] 退出登录后立即切回本地收藏列表，本地数据完整保留。
- [ ] 登录过期、网络失败、退出登录和账号切换均不会污染或丢失本地收藏。
- [ ] 无 Cookie/未登录状态下远程收藏接口正确提示需要登录。
- [ ] 收藏/取消收藏接口必须在用户明确操作后才发起，不得在自动化冒烟测试中擅自修改真实账号收藏。
- [ ] 网易云凭据安全保存；退出登录后清除本地凭据，并验证不会继续使用已退出账号的会话。

## 10. 首版页面结构（最终确认）

首版不开发独立 MV 详情页。用户确认采用两个常驻导航页面和一个播放视图：

- **MV 首页：** 搜索、推荐、最新 MV、排行榜；点击列表项直接打开播放器。
- **我的收藏：** 未登录展示系统本地收藏，登录后展示当前网易云账号远程收藏；登录/退出入口放在本页，不单独设置登录页面。
- **播放视图：** 独立播放器，不增加侧边栏导航入口；从首页或收藏页打开，关闭后返回原页面并恢复原有列表状态。

页面不得复用音乐业务队列、音乐播放状态或 B 站播放器。播放器只管理 MV 自身播放状态。
