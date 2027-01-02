package main

import (
	"embed"
	"fmt"
	"io/fs"
	"log"
	"log/slog"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/config"
	"github.com/dongguo4812/My-LiveHub/app/internal/core"
	"github.com/dongguo4812/My-LiveHub/app/internal/desktop"
	lolhex "github.com/dongguo4812/My-LiveHub/app/internal/lolhex"
	"github.com/dongguo4812/My-LiveHub/app/internal/shared/lcu"
	"github.com/dongguo4812/My-LiveHub/app/internal/shared/ocr"
	"github.com/dongguo4812/My-LiveHub/app/internal/shared"
	tft "github.com/dongguo4812/My-LiveHub/app/internal/tft"
	eventstream "github.com/dongguo4812/My-LiveHub/app/internal/events"
	applogging "github.com/dongguo4812/My-LiveHub/app/internal/logging"
	"github.com/dongguo4812/My-LiveHub/app/internal/media/imagecache"
	"github.com/dongguo4812/My-LiveHub/app/internal/media/resource"
	"github.com/dongguo4812/My-LiveHub/app/internal/platform"
	"github.com/dongguo4812/My-LiveHub/app/internal/platform/bilibili"
	"github.com/dongguo4812/My-LiveHub/app/internal/platform/kuaishou"
	"github.com/dongguo4812/My-LiveHub/app/internal/platform/huya"
	"github.com/dongguo4812/My-LiveHub/app/internal/platform/kuaishou/streamcapture"
	"github.com/dongguo4812/My-LiveHub/app/internal/singleinstance"
	"github.com/dongguo4812/My-LiveHub/app/internal/voice"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

var currentVersion = "0.1.0" // Overridden by release builds via -ldflags.

//go:embed all:frontend/dist
var assets embed.FS

//go:embed config/default/*.json
var embeddedDefaultConfig embed.FS

func main() {
	coreLogger := applogging.NewModuleLogger(nil, "core")
	fatalStartup := func(message string, err error) {
		coreLogger.Error(message, "error", err)
		os.Exit(1)
	}
	if len(os.Args) >= 2 && os.Args[1] == "--lcu-query-helper" {
		os.Exit(lcu.RunElevatedQueryHelper(os.Args))
	}
	if len(os.Args) >= 2 && os.Args[1] == "--kuaishou-stream-capture-helper" {
		os.Exit(streamcapture.RunElevatedHelper(os.Args))
	}
	if len(os.Args) == 3 && os.Args[1] == "--apply-update" {
		if err := desktop.RunUpdateHelper(os.Args[2]); err != nil {
			coreLogger.Error("apply update failed", "error", err)
			os.Exit(1)
		}
		return
	}
	// The updater invokes this lightweight mode to verify the version of the
	// executable after replacement without starting Wails or touching user data.
	if len(os.Args) == 3 && os.Args[1] == "--write-version" {
		if err := os.WriteFile(os.Args[2], []byte(currentVersion), 0o600); err != nil {
			os.Exit(2)
		}
		return
	}
	// Prevent multiple processes from opening the same configuration, logs,
	// databases, tray icon, and background services concurrently.
	acquired, instanceErr := singleinstance.Acquire()
	if instanceErr != nil {
		coreLogger.Error("无法检查程序实例状态", "error", instanceErr)
		os.Exit(1)
	}
	if !acquired {
		return
	}
	defer singleinstance.Release()

	environment := config.ResolveEnvironment(os.Args[1:])
	paths, err := config.ResolveRuntimePaths(environment)
	if err != nil {
		fatalStartup("initialize application data paths", err)
	}
	logDirectory := paths.LogsDir
	applicationLogger, loggerErr := applogging.New(logDirectory)
	if loggerErr != nil {
		coreLogger.Error("initialize application file logging", "directory", logDirectory, "error", loggerErr)
	}
	// Every application log producer uses this shared JSON handler.
	debugLogLevel := &slog.LevelVar{}
	debugLogLevel.Set(slog.LevelInfo)
	applicationLogHandler := applogging.NewHandlerWithLeveler(applicationLogger.Output(), debugLogLevel)
	applogging.SetDefaultHandler(applicationLogHandler)
	// Wails and some native integrations still emit through the standard Go logger.
	// Route that process-wide output through the same structured application handler.
	log.SetOutput(applogging.NewStandardLogWriter(applicationLogHandler, "core", slog.LevelInfo))
	log.SetFlags(0)
	coreLogger = applogging.NewModuleLogger(applicationLogHandler, "core")
	if applicationLogger != nil {
		coreLogger.Info("application logging initialized", "file", applicationLogger.Path())
		defer func() {
			if closeErr := applicationLogger.Close(); closeErr != nil {
				coreLogger.Error("close application log file", "error", closeErr)
			}
		}()
	}
	coreLogger.Info("starting My-LiveHub", "environment", environment, "workspace", paths.DataDir)

	var defaultConfigFS fs.FS
	if environment == config.EnvironmentDevelopment {
		defaultConfigFS = os.DirFS(paths.DefaultDir)
	} else {
		defaultConfigFS, err = fs.Sub(embeddedDefaultConfig, "config/default")
		if err != nil {
			fatalStartup("open embedded default configuration", err)
		}
	}
	configManager, err := config.NewManager(defaultConfigFS, paths.LocalDir)
	if err != nil {
		fatalStartup("initialize configuration manager", err)
	}
	appConfig, err := config.LoadTyped[config.AppConfig](configManager, "app.json", func(value config.AppConfig) error {
		return value.Validate()
	})
	if err != nil {
		fatalStartup("load application configuration", err)
	}
	if appConfig.Logging.ShowDebug {
		debugLogLevel.Set(slog.LevelDebug)
	}
	if applicationLogger != nil {
		retentionDays := appConfig.Logging.RetentionDays
		if retentionDays == 0 { retentionDays = config.DefaultLogRetentionDays }
		if retentionErr := applicationLogger.SetRetentionDays(retentionDays); retentionErr != nil {
			coreLogger.Warn("apply configured log retention", "retention_days", retentionDays, "error", retentionErr)
		} else {
			coreLogger.Info("log retention configured", "retention_days", retentionDays)
		}
	}
	danmakuDisplayConfig, err := config.LoadTyped[config.DanmakuDisplayConfig](configManager, "danmaku_display.json", func(value config.DanmakuDisplayConfig) error {
		return value.Validate()
	})
	if err != nil {
		fatalStartup("load danmaku display configuration", err)
	}
	danmakuWindowConfig, err := config.LoadTyped[config.DanmakuWindowConfig](configManager, "danmaku_window.json", func(value config.DanmakuWindowConfig) error {
		return value.Validate()
	})
	if err != nil {
		fatalStartup("load danmaku window configuration", err)
	}
	coreApp, err := core.New(configManager, appConfig)
	if err != nil {
		fatalStartup("initialize core application", err)
	}
	coreService := desktop.NewCoreService(coreApp)
	desktop.ConfigureCoreServiceLogger(coreService, applogging.NewModuleLogger(applicationLogHandler, "core"))

	credentialStore, err := bilibili.NewDPAPICredentialStoreAt(paths.SecureDir)
	if err != nil {
		fatalStartup("initialize Bilibili credential store", err)
	}
	bilibiliAuth, err := bilibili.NewAuthManager(credentialStore, nil)
	if err != nil {
		fatalStartup("initialize Bilibili authentication", err)
	}

	kuaishouCredentialStore, err := kuaishou.NewDPAPICredentialStoreAt(paths.SecureDir)
	if err != nil {
		fatalStartup("initialize Kuaishou credential store", err)
	}
	kuaishouAuth, err := kuaishou.NewAuthManager(kuaishouCredentialStore, nil)
	if err != nil {
		fatalStartup("initialize Kuaishou authentication", err)
	}
	kuaishouConfig, err := config.LoadTyped[config.KuaishouConfig](configManager, "kuaishou.json", func(value config.KuaishouConfig) error {
		return value.Validate()
	})
	if err != nil {
		fatalStartup("load Kuaishou configuration", err)
	}
	huyaCredentialStore, err := huya.NewDPAPICredentialStoreAt(paths.SecureDir)
	if err != nil { fatalStartup("initialize Huya credential store", err) }
	huyaAuth, err := huya.NewAuthManager(huyaCredentialStore, nil)
	if err != nil { fatalStartup("initialize Huya authentication", err) }
	huyaConfig, err := config.LoadTyped[config.HuyaConfig](configManager, "huya.json", func(value config.HuyaConfig) error { return value.Validate() })
	if err != nil { fatalStartup("load Huya configuration", err) }
	bilibiliConfig, err := config.LoadTyped[config.BilibiliConfig](configManager, "bilibili.json", func(value config.BilibiliConfig) error {
		return value.Validate()
	})
	if err != nil {
		fatalStartup("load Bilibili configuration", err)
	}
	bilibiliFanMedalProvider := bilibili.NewFanMedalProvider(bilibiliAuth, bilibiliConfig.RoomID)
	musicConfig, err := config.LoadMusicConfig(configManager)
	if err != nil {
		fatalStartup("load music configuration", err)
	}
	voiceConfig, err := config.LoadTyped[config.VoiceConfig](configManager, "voice.json", func(value config.VoiceConfig) error {
		return value.Validate()
	})
	if err != nil {
		fatalStartup("load voice configuration", err)
	}
	// Azure TTS has been removed. Reset legacy persisted selections to the default Edge voice.
	if voiceConfig.Engine == "azure" {
		voiceConfig.Engine = "edge"
		voiceConfig.Voice = "zh-CN-XiaoxiaoNeural"
	}
	live2dConfig, err := config.LoadTyped[config.Live2DConfig](configManager, "live2d.json", func(value config.Live2DConfig) error {
		return value.Validate()
	})
	if err != nil {
		fatalStartup("load Live2D configuration", err)
	}
	eventBus := eventstream.NewBus()
	bilibiliEvents := eventstream.NewBuffer(eventBus)
	requestNoticeBroker := desktop.NewRequestNoticeBroker()
	musicService := desktop.NewMusicService(configManager, musicConfig, bilibiliEvents)
mvPaths, pathErr := paths.ForModule("mv")
	if pathErr != nil {
		fatalStartup("resolve MV paths", pathErr)
	}
	mvService, err := desktop.NewMVService(mvPaths.CacheDir, paths.SecureDir)
	if err != nil {
		fatalStartup("initialize MV service", err)
	}
	desktop.ConfigureMusicServiceLogger(musicService, applogging.NewModuleLogger(applicationLogHandler, "music"))
	musicLyricsWindowService := desktop.NewMusicLyricsWindowService(musicService, applogging.NewModuleLogger(applicationLogHandler, "music"))
	bilibiliVideoResolver, err := bilibili.NewVideoResolver(bilibiliAuth, nil)
	if err != nil { fatalStartup("initialize Bilibili video resolver", err) }
	bilibiliWebViewService := desktop.NewBilibiliWebViewService(musicService, configManager)
	desktop.ConfigureBilibiliWebViewServiceLogger(bilibiliWebViewService, applogging.NewModuleLogger(applicationLogHandler, "bilibili"))
	videoQueueService, err := desktop.NewVideoQueueService(configManager, bilibiliConfig, bilibiliVideoResolver, bilibiliWebViewService, bilibiliEvents)
	if err != nil { fatalStartup("initialize Bilibili video queue service", err) }
	desktop.ConfigureVideoQueueServiceLogger(videoQueueService, applogging.NewModuleLogger(applicationLogHandler, "video"))
	musicService.SetRequestNoticeBroker(requestNoticeBroker)
	videoQueueService.SetRequestNoticeBroker(requestNoticeBroker)
	cacheDir := paths.CacheDir
	mediaCatalogRoot := filepath.Join(paths.CacheDir, "media-resources")
	mediaCatalog, catalogErr := resource.NewPersistentCatalog(mediaCatalogRoot)
	if catalogErr != nil {
		coreLogger.Warn("load local media resource catalog", "error", catalogErr)
	}
	if mediaCatalog == nil {
		mediaCatalog = resource.NewCatalog()
	}
	bilibiliAdapter, err := bilibili.NewAdapter(bilibiliAuth, bilibiliConfig.RoomID, bilibiliEvents)
	if err != nil {
		fatalStartup("initialize Bilibili adapter", err)
	}
	bilibiliAdapter.SetLogger(applogging.NewModuleLogger(applicationLogHandler, "bilibili"))
	bilibiliAdapter.SetMediaCatalog(mediaCatalog)
	kuaishouAdapter, err := kuaishou.NewAdapter(kuaishouAuth, kuaishouConfig.RoomID, bilibiliEvents, mediaCatalog)
	if err != nil {
		fatalStartup("initialize Kuaishou adapter", err)
	}
	huyaAdapter, err := huya.NewAdapter(huyaAuth, huyaConfig.RoomID, bilibiliEvents)
	if err != nil { fatalStartup("initialize Huya adapter", err) }
	huyaAdapter.SetMediaCatalog(mediaCatalog)

	// One shared authorization engine serves both request modules. Providers
	// remain platform-owned and resolve evidence only for their active room.
	fanMedalAuthorizer := platform.NewFanMedalAuthorizer(map[string]platform.FanMedalProvider{
		"bilibili": bilibiliFanMedalProvider,
		"kuaishou": kuaishouAdapter,
		"huya": huyaAdapter,
	})
	musicService.SetFanMedalAuthorizer(fanMedalAuthorizer)
	videoQueueService.SetFanMedalAuthorizer(fanMedalAuthorizer)

	platformManager := platform.NewManager()
	if err := platformManager.Register(bilibiliAdapter); err != nil {
		fatalStartup("register Bilibili adapter", err)
	}
	if err := platformManager.Register(kuaishouAdapter); err != nil {
		fatalStartup("register Kuaishou adapter", err)
	}
	if err := platformManager.Register(huyaAdapter); err != nil { fatalStartup("register Huya adapter", err) }
	if err := coreApp.Modules().Register("platform-connections", platformManager); err != nil {
		fatalStartup("register platform connection module", err)
	}

	platformService := desktop.NewPlatformService(platformManager, bilibiliEvents, mediaCatalog)
	desktop.ConfigurePlatformServiceLogger(platformService, applogging.NewModuleLogger(applicationLogHandler, "platform"))
	var wailsApp *application.App
	voiceService, err := voice.NewService(bilibiliEvents, configManager, voiceConfig, func(name string, data any) error {
		if wailsApp == nil {
			return fmt.Errorf("Wails application is not ready")
		}
		window, ok := wailsApp.Window.GetByName("LiveHub-Main")
		if !ok {
			return fmt.Errorf("main window is not ready")
		}
		window.EmitEvent(name, data)
		return nil
	})
	if err != nil {
		fatalStartup("initialize voice service", err)
	}
	voice.ConfigureVoiceServiceLogger(voiceService, applogging.NewModuleLogger(applicationLogHandler, "voice"))
	interactionRuleService, err := desktop.NewInteractionRuleService(configManager, bilibiliEvents, voiceService)
	if err != nil { fatalStartup("initialize interaction rule service", err) }
	desktop.ConfigureInteractionRuleServiceLogger(interactionRuleService, applogging.NewModuleLogger(applicationLogHandler, "interaction"))
	if err := coreApp.Modules().Register("voice", voice.NewModule(voiceService)); err != nil {
		fatalStartup("register voice module", err)
	}
	if err := coreApp.Modules().Register("music", desktop.NewMusicModule(musicService)); err != nil {
		fatalStartup("register music module", err)
	}
if err := coreApp.Modules().Register("mv", desktop.NewMVModule(mvService)); err != nil {
		fatalStartup("register MV module", err)
	}
	if err := coreApp.Modules().Register("video", desktop.NewVideoModule(videoQueueService)); err != nil {
		fatalStartup("register video module", err)
	}
	live2DPaths, pathErr := paths.ForModule("live2d")
	if pathErr != nil { fatalStartup("resolve Live2D paths", pathErr) }
	live2DModelRoot := filepath.Join(live2DPaths.CacheDir, "models")
	live2dService := desktop.NewLive2DService(configManager, live2dConfig, live2DModelRoot)
	desktop.ConfigureLive2DServiceLogger(live2dService, applogging.NewModuleLogger(applicationLogHandler, "live2d"))
	if err := coreApp.Modules().Register("live2d", desktop.NewLive2DModule(live2dService)); err != nil {
		fatalStartup("register Live2D module", err)
	}

	// TFT has its own typed configuration and module lifecycle. It is registered
	// independently from LOL Hex while sharing the application's LCU and OCR
	// services through the shared service manager.
	tftConfig, err := config.LoadTyped[config.TFTConfig](configManager, "tft.json", func(value config.TFTConfig) error {
		return value.Validate()
	})
	if err != nil {
		fatalStartup("load TFT configuration", err)
	}
	lolHexConfig, err := configManager.Load("lol_hex_display.json")
	if err != nil {
		fatalStartup("load LOL Hex configuration", err)
	}
	if err := configManager.Save("lol_hex_display.json", lolHexConfig); err != nil {
		fatalStartup("persist LOL Hex configuration defaults", err)
	}
	applicationPath, err := os.Executable()
	if err != nil {
		fatalStartup("resolve application executable", err)
	}
	applicationRoot := filepath.Dir(applicationPath)
	if filepath.Base(applicationRoot) == "bin" {
		// Wails development/release builds place the executable in app/bin.
		applicationRoot = filepath.Dir(applicationRoot)
	}
	hexPaths, pathErr := paths.ForModule("lolhex")
	if pathErr != nil { fatalStartup("resolve LOL Hex paths", pathErr) }
	hexCacheDir := hexPaths.CacheDir
	// LOL Hex page templates and styles are embedded in the main executable.
	// Its writable state, cache, logs, and screenshots use centralized paths.
	lolHexLogDir := hexPaths.LogsDir
	monitorService := desktop.NewMonitorServiceWithPlatformManager(logDirectory, platformManager, lolHexLogDir)
	desktop.ConfigureMonitorServiceLogger(monitorService, applogging.NewModuleLogger(applicationLogHandler, "monitor"))
	monitorService.StartFrontendHeartbeatWatchdog(15*time.Second, 45*time.Second)
	monitorService.StartSystemMetricsSampler(10 * time.Second)
	// LCU and OCR are application-scoped shared services. Exactly one game module
	// may own them at a time; the final release stops both services.
	lolClientPath, _ := lolHexConfig["lol_client_path"].(string)
	lcuService := lcu.NewService(lolClientPath)
	sharedRuntimeRoot := filepath.Join(applicationRoot, "modules", "shared")
	if environment == config.EnvironmentDevelopment {
		if workingDir, getwdErr := os.Getwd(); getwdErr == nil {
			sharedRuntimeRoot = filepath.Join(workingDir, "internal", "shared")
		}
	}
	pythonRuntimeRoot := filepath.Join(sharedRuntimeRoot, "python")
	ocrRuntimeRoot := filepath.Join(sharedRuntimeRoot, "ocr", "runtime")
	ocrService, err := ocr.NewService(ocrRuntimeRoot, pythonRuntimeRoot)
	if err != nil {
		fatalStartup("initialize shared OCR service", err)
	}
	ocrService.SetLogger(applogging.NewModuleLogger(applicationLogHandler, "ocr"))
	sharedScreenshotRuntimeRoot := filepath.Join(sharedRuntimeRoot, "screenshot_selector")
	screenshotTempRoot := paths.TempDir
	screenshotRelativeDir := "screenshots/inbox"
	if configured, ok := lolHexConfig["screenshot_dir"].(string); ok && configured != "" { screenshotRelativeDir = configured }
	hexScreenshotDir, err := lolhex.ResolveScreenshotDirectory(hexCacheDir, screenshotRelativeDir)
	if err != nil { fatalStartup("initialize LOL Hex screenshot import directory", err) }
	screenshotSelectorService, err := shared.NewScreenshotSelectorService(sharedScreenshotRuntimeRoot, pythonRuntimeRoot, hexScreenshotDir, screenshotTempRoot)
	if err != nil { fatalStartup("initialize shared screenshot selector", err) }
	screenshotSelectorService.SetLogger(applogging.NewModuleLogger(applicationLogHandler, "screenshot"))
	sharedServices, err := shared.NewManager(lcuService, ocrService, screenshotSelectorService)
	if err != nil {
		fatalStartup("initialize shared game services", err)
	}
	if err := sharedServices.SetServiceNames("LCU", "OCR", "截图选择器"); err != nil {
		fatalStartup("configure shared game services", err)
	}
	var lolHexService *lolhex.LOLHexService
	lolHexService, err = lolhex.NewLOLHexService(hexCacheDir, filepath.Join(paths.LocalDir, "lol_hex_display.json"), lcuService, ocrService, screenshotSelectorService)
	if err != nil {
		coreLogger.Error("LOL Hex built-in module unavailable", "error", err)
	} else {
		lolhex.ConfigureLogger(lolHexService, applogging.NewModuleLogger(applicationLogHandler, "lolhex"))
	}
	// TFT source code stays under app/internal/tft. Its writable
	// runtime data uses the centralized module storage paths in every environment.
	tftPaths, pathErr := paths.ForModule("tft")
	if pathErr != nil { fatalStartup("resolve TFT paths", pathErr) }
	tftService := tft.NewTFTServiceWithConfigManager(tftConfig, tftPaths.CacheDir, lcuService, ocrService, configManager)
	tftService.SetScreenshotSelector(screenshotSelectorService)
	tft.ConfigureLogger(tftService, applogging.NewModuleLogger(applicationLogHandler, "tft"))
	if err := coreApp.Modules().Register("tft", tft.NewTFTModule(tftService, sharedServices)); err != nil {
		fatalStartup("register TFT module", err)
	}
	// Hex is a built-in, manually started module. Register it even when its
	// runtime resources are missing so the module manager can report a clear
	// startup error instead of silently hiding it from the module list.
	if err := coreApp.Modules().Register("lol-hex-display", lolhex.NewLOLHexModule(lolHexService, sharedServices)); err != nil {
		fatalStartup("register LOL Hex module", err)
	}
	bilibiliSettingsService := desktop.NewBilibiliSettingsService(configManager, bilibiliConfig, bilibiliAdapter, bilibiliFanMedalProvider)
	desktop.ConfigureBilibiliSettingsServiceLogger(bilibiliSettingsService, applogging.NewModuleLogger(applicationLogHandler, "bilibili"))
	bilibiliAuthService := desktop.NewBilibiliAuthService(bilibiliAuth, platformManager)
	desktop.ConfigureBilibiliAuthServiceLogger(bilibiliAuthService, applogging.NewModuleLogger(applicationLogHandler, "bilibili"))
	kuaishouAuthService := desktop.NewKuaishouAuthService(kuaishouAuth, platformManager, configManager)
	kuaishouAuthService.SetAdapter(kuaishouAdapter)
	kuaishouSettingsService := desktop.NewKuaishouSettingsService(configManager, kuaishouConfig, kuaishouAdapter)
	huyaAuthService := desktop.NewHuyaAuthService(huyaAuth, platformManager)
	huyaAuthService.SetAdapter(huyaAdapter)
	huyaSettingsService := desktop.NewHuyaSettingsService(configManager, huyaConfig, huyaAdapter)
	gameServicesMonitorService := desktop.NewGameServicesMonitorService(sharedServices, lcuService, ocrService)
	assetHandler := application.AssetFileServerFS(assets)
	imageCache, cacheErr := imagecache.NewWithPolicies(filepath.Join(cacheDir, "media-images"), assetHandler, map[string]imagecache.URLPolicy{"bilibili": imagecache.BilibiliURLPolicy, "kuaishou": imagecache.KuaishouURLPolicy, "huya": imagecache.HuyaURLPolicy})
	if cacheErr != nil { coreLogger.Warn("initialize local media image cache", "error", cacheErr) } else { assetHandler = imageCache; platformService.SetMediaImageCache(imageCache); imageCache.RefreshStats() }
	assetHandler = desktop.WrapLive2DAssetHandler(live2dService, assetHandler)
	danmakuDisplayService := desktop.NewDanmakuDisplayService(configManager, danmakuDisplayConfig, danmakuWindowConfig, bilibiliEvents, imageCache)
	desktop.ConfigureDanmakuDisplayServiceLogger(danmakuDisplayService, applogging.NewModuleLogger(applicationLogHandler, "danmaku"))
	sceneAssets := assetHandler
	if environment == config.EnvironmentDevelopment {
		vitePort := os.Getenv("WAILS_VITE_PORT")
		if vitePort == "" {
			vitePort = "8769"
		}
		viteURL, parseErr := url.Parse("http://127.0.0.1:" + vitePort)
		if parseErr != nil {
			fatalStartup("configure scene development asset proxy", parseErr)
		}
		sceneAssets = httputil.NewSingleHostReverseProxy(viteURL)
	}
	sceneAssets = desktop.WrapLive2DAssetHandler(live2dService, sceneAssets)
	sceneService, err := desktop.NewSceneService(configManager, bilibiliEvents, sceneAssets, musicService, videoQueueService, live2dService)
	if err != nil { fatalStartup("initialize scene browser source service", err) }
	desktop.ConfigureSceneServiceLogger(sceneService, applogging.NewModuleLogger(applicationLogHandler, "scene"))
	sceneService.SetRequestNoticeBroker(requestNoticeBroker)
	desktop.AttachScenePlaybackSnapshotEmitter(musicService, sceneService.PublishMusicPlaybackSnapshot)
	desktop.AttachTFTDisplayProvider(sceneService, tftService)
	appearanceService := desktop.NewAppearanceService(configManager, appConfig, applicationLogger)
	desktop.ConfigureAppearanceServiceLogger(appearanceService, applogging.NewModuleLogger(applicationLogHandler, "appearance"))
	desktop.ConfigureAppearanceServiceDebugLevel(appearanceService, debugLogLevel)
	// Keep DEBUG available in both development and production. Only records
	// explicitly marked polling=true are rate-limited by the shared handler.
	wailsLogLevel := slog.LevelDebug
	wailsLogger := slog.New(applicationLogHandler).With("module", "core")
	updateTempRoot := paths.TempDir
	updateService := desktop.NewUpdateServiceWithTempRoot(currentVersion, applicationPath, updateTempRoot, func() { if wailsApp != nil { wailsApp.Quit() } })
	desktop.ConfigureUpdateServiceLogger(updateService, applogging.NewModuleLogger(applicationLogHandler, "updater"))
	windowsOptions := application.WindowsOptions{}
	if os.Getenv("MYLIVEHUB_MEMORY_DIAGNOSTICS") == "1" {
		// Enable CDP only for the dedicated memory-diagnostics run. Normal launches
		// keep the default WebView2 browser arguments unchanged.
		windowsOptions.AdditionalBrowserArgs = []string{"--remote-debugging-port=9222", "--autoplay-policy=no-user-gesture-required"}
	}
	app := application.New(application.Options{
		Windows: windowsOptions,
		Logger: wailsLogger,
		LogLevel: wailsLogLevel,
		Name:        "My-LiveHub",
		Description: "多平台综合直播互动辅助平台",
		Assets: application.AssetOptions{Handler: assetHandler},
		RawMessageHandler: func(window application.Window, message string, originInfo *application.OriginInfo) {
			origin, topOrigin := "", ""
			if originInfo != nil {
				origin, topOrigin = originInfo.Origin, originInfo.TopOrigin
			}
			desktop.HandleHTMLAudioTimeupdateRawMessage(musicService, window.Name(), message, origin, topOrigin)
			desktop.HandleFrontendHeartbeatRawMessage(monitorService, window.Name(), message, origin, topOrigin)
			desktop.HandleBilibiliWebViewRawMessage(bilibiliWebViewService, window.Name(), message, origin, topOrigin)
		},
		Services: []application.Service{
			application.NewService(coreService),
			application.NewService(lolHexService),
			application.NewService(tftService),
			application.NewService(updateService),
			application.NewService(monitorService),
			application.NewService(gameServicesMonitorService),
			application.NewService(platformService),
			application.NewService(bilibiliAuthService),
			application.NewService(kuaishouAuthService),
			application.NewService(kuaishouSettingsService),
			application.NewService(huyaAuthService),
			application.NewService(huyaSettingsService),
			application.NewService(bilibiliSettingsService),
			application.NewService(appearanceService),
			application.NewService(danmakuDisplayService),
			application.NewService(sceneService),
			application.NewService(voiceService),
			application.NewService(interactionRuleService),
			application.NewService(musicService),
			application.NewService(mvService),
			application.NewService(musicLyricsWindowService),
			application.NewService(videoQueueService),
			application.NewService(live2dService),
			application.NewService(bilibiliWebViewService),
		},
	})

	wailsApp = app
	tft.AttachEventEmitter(tftService, func(name string, data any) {
		if mainWindow, ok := app.Window.GetByName("LiveHub-Main"); ok { mainWindow.EmitEvent(name, data) }
	})
	desktop.AttachVideoQueueSnapshotEmitter(videoQueueService, func(snapshot desktop.VideoQueueSnapshot) {
		if mainWindow, ok := app.Window.GetByName("LiveHub-Main"); ok {
			mainWindow.EmitEvent("video:queue-snapshot", snapshot)
		}
	})
	monitorService.AttachWebView2Monitoring(app)
	desktop.AttachHTMLAudioPlayback(musicService, app)
	platformService.SetApplication(app, appConfig.Appearance.Theme == "light")
	platformManager.SetSnapshotHandler(func(snapshot []platform.ConnectionSnapshot) {
		if mainWindow, ok := app.Window.GetByName("LiveHub-Main"); ok {
			mainWindow.EmitEvent("platform:status", snapshot)
		}
	})
	desktop.AttachDanmakuDisplayApplication(danmakuDisplayService, app)
	desktop.AttachMusicLyricsWindowApplication(musicLyricsWindowService, app)
	desktop.AttachBilibiliWebViewApplication(bilibiliWebViewService, app)
	desktop.AttachMVPlayerWindowApplication(mvService, app)
	var stopAutomaticMemoryCleanup func()
	app.OnShutdown(func() {
		if stopAutomaticMemoryCleanup != nil {
			stopAutomaticMemoryCleanup()
		}
		coreLogger.Info("application shutdown started")
		danmakuDisplayService.CloseWindowForShutdown()
		if err := sceneService.Shutdown(); err != nil { coreLogger.Error("stop scene browser source service", "error", err) }
		musicLyricsWindowService.CloseWindowForShutdown()
		videoQueueService.Close()
		bilibiliWebViewService.CloseWindowForShutdown()
		mvService.CloseMVPlayerWindowForShutdown()
		if err := musicService.Shutdown(); err != nil {
			coreLogger.Error("stop music playback engine", "error", err)
		}
		if err := mediaCatalog.Close(); err != nil {
			coreLogger.Error("flush local media resource catalog", "error", err)
		}
	})

	background := application.NewRGBA(18, 20, 27, 255)
	if appConfig.Appearance.Theme == "light" {
		background = application.NewRGBA(245, 247, 251, 255)
	}
	mainWindow := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: "LiveHub-Main", Title: "My-LiveHub", Width: 1440, Height: 900,
		MinWidth: 1100, MinHeight: 680, BackgroundColour: background, URL: "/",
	})
	desktop.AttachCoreStatusSnapshotEmitter(coreService, func(snapshot desktop.CoreStatusSnapshot) {
		if mainWindow.IsVisible() { desktop.ExecWindowJSON(mainWindow, "mylivehub:core-status", snapshot) }
	})
	desktop.AttachMusicViewSnapshotEmitter(musicService, func(snapshot desktop.MusicViewSnapshot) {
		if mainWindow.IsVisible() { desktop.ExecWindowJSON(mainWindow, "mylivehub:music-view-snapshot", snapshot) }
	})
	desktop.AttachSystemMetricsEmitter(monitorService, func(snapshot desktop.SystemMetricsSnapshot) {
		if !mainWindow.IsVisible() { return }
		mainWindow.EmitEvent("monitor:metrics", snapshot)
		mainWindow.EmitEvent("monitor:game-services", gameServicesMonitorService.GetSnapshot())
	})
	logMainWindowState := func(reason string) {
		coreLogger.Debug("LiveHub-Main state changed", "event", reason, "visible", mainWindow.IsVisible(), "minimised", mainWindow.IsMinimised(), "maximised", mainWindow.IsMaximised(), "focused", mainWindow.IsFocused())
	}
	for _, item := range []struct {
		event events.WindowEventType
		name  string
	}{
		{events.Common.WindowShow, "show"},
		{events.Common.WindowHide, "hide"},
		{events.Common.WindowFocus, "focus"},
		{events.Common.WindowLostFocus, "lost_focus"},
		{events.Common.WindowMinimise, "minimise"},
		{events.Common.WindowUnMinimise, "unminimise"},
		{events.Common.WindowRestore, "restore"},
	} {
		item := item
		mainWindow.OnWindowEvent(item.event, func(_ *application.WindowEvent) {
			logMainWindowState(item.name)
			switch item.name {
			case "hide", "minimise":
				monitorService.SetFrontendMonitoringSuspended(true)
			case "show", "unminimise", "restore":
				monitorService.SetFrontendMonitoringSuspended(false)
			}
		})
	}
	showMainWindow := func(reason string) {
		logMainWindowState(reason + "_before")
		mainWindow.Show()
		logMainWindowState(reason + "_after_show")
		mainWindow.Focus()
		logMainWindowState(reason + "_after_focus")
	}
	coreLogger.Debug("main window created")
	// Restore auxiliary windows only after the main WebView runtime is ready.
	// Creating the transparent overlay before app.Run() can initialise its
	// WebView before the native event loop and break transparent composition.
	mainWindow.OnWindowEvent(events.Common.WindowRuntimeReady, func(_ *application.WindowEvent) {
		logMainWindowState("runtime_ready")
		if os.Getenv("MYLIVEHUB_MEMORY_DIAGNOSTICS_LYRICS_OVERLAY") == "1" {
			if err := musicLyricsWindowService.OpenWindow(); err != nil {
				coreLogger.Error("open diagnostic desktop lyrics overlay", "error", err)
			}
		}
		if danmakuWindowConfig.OpenOnStartup {
			if err := danmakuDisplayService.OpenWindow(); err != nil {
				coreLogger.Error("restore danmaku overlay window", "error", err)
			}
		}
		// Wait for the main WebView runtime and startup modules/windows to settle
		// before the first cleanup. Subsequent cleanups run hourly.
		stopAutomaticMemoryCleanup = desktop.StartAutomaticMemoryCleanupAfter(coreLogger, 30*time.Second, time.Hour)
	})
	// Respect the user's persisted close-window behavior.
	mainWindow.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		logMainWindowState("closing")
		event.Cancel()
		if appearanceService.GetWindowCloseBehavior() == config.WindowCloseExit {
			app.Quit()
			return
		}
		mainWindow.Hide()
	})

	// Keep the app available in the Windows notification area while its window is hidden.
	tray := app.SystemTray.New()
	tray.SetIcon(createTrayIcon()).SetTooltip("My-LiveHub")
	trayMenu := app.NewMenu()
	// The tray popup temporarily owns foreground activation. Defer the
	// settings navigation until the main window has actually regained focus;
	// navigating its WebView during native window activation can disturb the
	// separate transparent danmaku WebView composition on Windows.
	var trayCheckUpdatesPending atomic.Bool
	mainWindow.OnWindowEvent(events.Common.WindowFocus, func(_ *application.WindowEvent) {
		pending := trayCheckUpdatesPending.Swap(false)
		if pending {
			mainWindow.EmitEvent("tray-check-updates", nil)
		}
	})
	trayMenu.Add("显示主界面").OnClick(func(_ *application.Context) {
		coreLogger.Info("user action: show main window from tray menu")
		showMainWindow("tray_menu_show")
	})
	trayMenu.Add("检查更新").OnClick(func(_ *application.Context) {
		coreLogger.Info("user action: check updates from tray menu")
		trayCheckUpdatesPending.Store(true)
		showMainWindow("tray_menu_check_updates")
	})
	trayMenu.AddSeparator()
	trayMenu.Add("退出 My-LiveHub").OnClick(func(_ *application.Context) {
		coreLogger.Info("user action: quit from tray menu")
		app.Quit()
	})
	tray.SetMenu(trayMenu)
	tray.OnClick(func() {
		logMainWindowState("tray_click_before")
		coreLogger.Info("user action: tray icon clicked")
		if mainWindow.IsVisible() {
			coreLogger.Info("user action: hide main window")
			mainWindow.Hide()
			logMainWindowState("tray_click_after_hide")
			return
		}
		coreLogger.Info("user action: show and focus main window")
		showMainWindow("tray_click_restore")
	})
	if err := app.Run(); err != nil {
		coreLogger.Error("Wails application exited with error", "error", err)
		os.Exit(1)
	}
}
