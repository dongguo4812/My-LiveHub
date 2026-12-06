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
	if len(os.Args) >= 2 && os.Args[1] == "--lcu-query-helper" {
		os.Exit(lcu.RunElevatedQueryHelper(os.Args))
	}
	if len(os.Args) == 3 && os.Args[1] == "--apply-update" {
		if err := desktop.RunUpdateHelper(os.Args[2]); err != nil {
			fmt.Fprintf(os.Stderr, "apply update: %v\\n", err)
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
		fmt.Fprintf(os.Stderr, "无法检查程序实例状态：%v\n", instanceErr)
		os.Exit(1)
	}
	if !acquired {
		return
	}
	defer singleinstance.Release()

	environment := config.ResolveEnvironment(os.Args[1:])
	paths, err := config.ResolveRuntimePaths(environment)
	if err != nil {
		log.Fatalf("initialize application data paths: %v", err)
	}
	logDirectory := paths.LogsDir
	applicationLogger, loggerErr := applogging.New(logDirectory)
	if loggerErr != nil {
		log.Printf("initialize application file logging at %q: %v", logDirectory, loggerErr)
	}
	// Every Go, Wails, and legacy log.Logger producer shares this handler.
	// JSON records carry a stable module field and explicit polling metadata.
	debugLogLevel := &slog.LevelVar{}
	debugLogLevel.Set(slog.LevelInfo)
	applicationLogHandler := applogging.NewHandlerWithLeveler(applicationLogger.Output(), debugLogLevel)
	applogging.SetDefaultHandler(applicationLogHandler)
	log.SetOutput(applogging.NewWriter(applicationLogHandler, "core", slog.LevelInfo))
	log.SetPrefix("")
	log.SetFlags(0)
	if applicationLogger != nil {
		log.Printf("application logging initialized; file=%s", applicationLogger.Path())
		defer func() {
			if closeErr := applicationLogger.Close(); closeErr != nil {
				log.Printf("close application log file: %v", closeErr)
			}
		}()
	}
	log.Printf("starting My-LiveHub (environment=%s, workspace=%s)", environment, paths.DataDir)

	var defaultConfigFS fs.FS
	if environment == config.EnvironmentDevelopment {
		defaultConfigFS = os.DirFS(paths.DefaultDir)
	} else {
		defaultConfigFS, err = fs.Sub(embeddedDefaultConfig, "config/default")
		if err != nil {
			log.Fatalf("open embedded default configuration: %v", err)
		}
	}
	configManager, err := config.NewManager(defaultConfigFS, paths.LocalDir)
	if err != nil {
		log.Fatalf("initialize configuration manager: %v", err)
	}
	appConfig, err := config.LoadTyped[config.AppConfig](configManager, "app.json", func(value config.AppConfig) error {
		return value.Validate()
	})
	if err != nil {
		log.Fatalf("load application configuration: %v", err)
	}
	if appConfig.Logging.ShowDebug {
		debugLogLevel.Set(slog.LevelDebug)
	}
	if applicationLogger != nil {
		retentionDays := appConfig.Logging.RetentionDays
		if retentionDays == 0 { retentionDays = config.DefaultLogRetentionDays }
		if retentionErr := applicationLogger.SetRetentionDays(retentionDays); retentionErr != nil {
			log.Printf("apply configured log retention (%d days): %v", retentionDays, retentionErr)
		} else {
			log.Printf("log retention configured: %d days", retentionDays)
		}
	}
	danmakuDisplayConfig, err := config.LoadTyped[config.DanmakuDisplayConfig](configManager, "danmaku_display.json", func(value config.DanmakuDisplayConfig) error {
		return value.Validate()
	})
	if err != nil {
		log.Fatalf("load danmaku display configuration: %v", err)
	}
	danmakuWindowConfig, err := config.LoadTyped[config.DanmakuWindowConfig](configManager, "danmaku_window.json", func(value config.DanmakuWindowConfig) error {
		return value.Validate()
	})
	if err != nil {
		log.Fatalf("load danmaku window configuration: %v", err)
	}
	coreApp, err := core.New(configManager, appConfig)
	if err != nil {
		log.Fatalf("initialize core application: %v", err)
	}
	coreService := desktop.NewCoreService(coreApp)
	desktop.ConfigureCoreServiceLogger(coreService, applogging.NewModuleLogger(applicationLogHandler, "core"))

	credentialStore, err := bilibili.NewDPAPICredentialStoreAt(paths.SecureDir)
	if err != nil {
		log.Fatalf("initialize Bilibili credential store: %v", err)
	}
	bilibiliAuth, err := bilibili.NewAuthManager(credentialStore, nil)
	if err != nil {
		log.Fatalf("initialize Bilibili authentication: %v", err)
	}
	bilibiliConfig, err := config.LoadTyped[config.BilibiliConfig](configManager, "bilibili.json", func(value config.BilibiliConfig) error {
		return value.Validate()
	})
	if err != nil {
		log.Fatalf("load Bilibili configuration: %v", err)
	}
	fanMedalChecker := bilibili.NewFanMedalChecker(bilibiliAuth, bilibiliConfig.RoomID)
	musicConfig, err := config.LoadMusicConfig(configManager)
	if err != nil {
		log.Fatalf("load music configuration: %v", err)
	}
	voiceConfig, err := config.LoadTyped[config.VoiceConfig](configManager, "voice.json", func(value config.VoiceConfig) error {
		return value.Validate()
	})
	if err != nil {
		log.Fatalf("load voice configuration: %v", err)
	}
	live2dConfig, err := config.LoadTyped[config.Live2DConfig](configManager, "live2d.json", func(value config.Live2DConfig) error {
		return value.Validate()
	})
	if err != nil {
		log.Fatalf("load Live2D configuration: %v", err)
	}
	eventBus := eventstream.NewBus()
	bilibiliEvents := eventstream.NewBuffer(eventBus)
	requestNoticeBroker := desktop.NewRequestNoticeBroker()
	musicService := desktop.NewMusicServiceWithFanMedalChecker(configManager, musicConfig, fanMedalChecker, bilibiliEvents)
	desktop.ConfigureMusicServiceLogger(musicService, applogging.NewModuleLogger(applicationLogHandler, "music"))
	musicLyricsWindowService := desktop.NewMusicLyricsWindowService(musicService, applogging.NewModuleLogger(applicationLogHandler, "music"))
	bilibiliVideoResolver, err := bilibili.NewVideoResolver(bilibiliAuth, nil)
	if err != nil { log.Fatalf("initialize Bilibili video resolver: %v", err) }
	bilibiliWebViewService := desktop.NewBilibiliWebViewService(musicService, configManager)
	desktop.ConfigureBilibiliWebViewServiceLogger(bilibiliWebViewService, applogging.NewModuleLogger(applicationLogHandler, "bilibili"))
	videoQueueService, err := desktop.NewVideoQueueServiceWithFanMedalChecker(configManager, bilibiliConfig, bilibiliVideoResolver, bilibiliWebViewService, bilibiliEvents, fanMedalChecker)
	if err != nil { log.Fatalf("initialize Bilibili video queue service: %v", err) }
	desktop.ConfigureVideoQueueServiceLogger(videoQueueService, applogging.NewModuleLogger(applicationLogHandler, "video"))
	musicService.SetRequestNoticeBroker(requestNoticeBroker)
	videoQueueService.SetRequestNoticeBroker(requestNoticeBroker)
	cacheDir := paths.CacheDir
	mediaCatalogRoot := filepath.Join(paths.CacheDir, "media-resources")
	mediaCatalog, catalogErr := resource.NewPersistentCatalog(mediaCatalogRoot)
	if catalogErr != nil {
		log.Printf("load local media resource catalog: %v", catalogErr)
	}
	if mediaCatalog == nil {
		mediaCatalog = resource.NewCatalog()
	}
	bilibiliAdapter, err := bilibili.NewAdapter(bilibiliAuth, bilibiliConfig.RoomID, bilibiliEvents)
	if err != nil {
		log.Fatalf("initialize Bilibili adapter: %v", err)
	}
	bilibiliAdapter.SetLogger(applogging.NewModuleLogger(applicationLogHandler, "bilibili"))
	bilibiliAdapter.SetMediaCatalog(mediaCatalog)

	platformManager := platform.NewManager()
	if err := platformManager.Register(bilibiliAdapter); err != nil {
		log.Fatalf("register Bilibili adapter: %v", err)
	}
	if err := coreApp.Modules().Register("platform-connections", platformManager); err != nil {
		log.Fatalf("register platform connection module: %v", err)
	}

	platformService := desktop.NewPlatformService(platformManager, bilibiliEvents, mediaCatalog)
	desktop.ConfigurePlatformServiceLogger(platformService, applogging.NewModuleLogger(applicationLogHandler, "platform"))
	var wailsApp *application.App
	voiceService, err := voice.NewService(bilibiliEvents, configManager, voiceConfig, func(name string, data any) error {
		if wailsApp == nil {
			return fmt.Errorf("Wails application is not ready")
		}
		window, ok := wailsApp.Window.GetByName("main-window")
		if !ok {
			return fmt.Errorf("main window is not ready")
		}
		window.EmitEvent(name, data)
		return nil
	})
	if err != nil {
		log.Fatalf("initialize voice service: %v", err)
	}
	voice.ConfigureVoiceServiceLogger(voiceService, applogging.NewModuleLogger(applicationLogHandler, "voice"))
	interactionRuleService, err := desktop.NewInteractionRuleService(configManager, bilibiliEvents, voiceService)
	if err != nil { log.Fatalf("initialize interaction rule service: %v", err) }
	desktop.ConfigureInteractionRuleServiceLogger(interactionRuleService, applogging.NewModuleLogger(applicationLogHandler, "interaction"))
	if err := coreApp.Modules().Register("voice", voice.NewModule(voiceService)); err != nil {
		log.Fatalf("register voice module: %v", err)
	}
	if err := coreApp.Modules().Register("music", desktop.NewMusicModule(musicService)); err != nil {
		log.Fatalf("register music module: %v", err)
	}
	if err := coreApp.Modules().Register("video", desktop.NewVideoModule(videoQueueService)); err != nil {
		log.Fatalf("register video module: %v", err)
	}
	live2DPaths, pathErr := paths.ForModule("live2d")
	if pathErr != nil { log.Fatalf("resolve Live2D paths: %v", pathErr) }
	live2DModelRoot := filepath.Join(live2DPaths.CacheDir, "models")
	live2dService := desktop.NewLive2DService(configManager, live2dConfig, live2DModelRoot)
	desktop.ConfigureLive2DServiceLogger(live2dService, applogging.NewModuleLogger(applicationLogHandler, "live2d"))
	if err := coreApp.Modules().Register("live2d", desktop.NewLive2DModule(live2dService)); err != nil {
		log.Fatalf("register Live2D module: %v", err)
	}

	// TFT has its own typed configuration and module lifecycle. It is registered
	// independently from LOL Hex while sharing the application's LCU and OCR
	// services through the shared service manager.
	tftConfig, err := config.LoadTyped[config.TFTConfig](configManager, "tft.json", func(value config.TFTConfig) error {
		return value.Validate()
	})
	if err != nil {
		log.Fatalf("load TFT configuration: %v", err)
	}
	lolHexConfig, err := configManager.Load("lol_hex_display.json")
	if err != nil {
		log.Fatalf("load LOL Hex configuration: %v", err)
	}
	if err := configManager.Save("lol_hex_display.json", lolHexConfig); err != nil {
		log.Fatalf("persist LOL Hex configuration defaults: %v", err)
	}
	applicationPath, err := os.Executable()
	if err != nil {
		log.Fatalf("resolve application executable: %v", err)
	}
	applicationRoot := filepath.Dir(applicationPath)
	if filepath.Base(applicationRoot) == "bin" {
		// Wails development/release builds place the executable in app/bin.
		applicationRoot = filepath.Dir(applicationRoot)
	}
	hexPaths, pathErr := paths.ForModule("lolhex")
	if pathErr != nil { log.Fatalf("resolve LOL Hex paths: %v", pathErr) }
	hexCacheDir := hexPaths.CacheDir
	// LOL Hex page templates and styles are embedded in the main executable.
	// Its writable state, cache, logs, and screenshots use centralized paths.
	lolHexLogDir := hexPaths.LogsDir
	monitorService := desktop.NewMonitorServiceWithPlatformManager(logDirectory, platformManager, lolHexLogDir)
	desktop.ConfigureMonitorServiceLogger(monitorService, applogging.NewModuleLogger(applicationLogHandler, "monitor"))
	monitorService.StartFrontendHeartbeatWatchdog(15*time.Second, 45*time.Second)
	monitorService.StartSystemMetricsSampler(5 * time.Second)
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
		log.Fatalf("initialize shared OCR service: %v", err)
	}
	ocrService.SetLogger(applogging.NewModuleLogger(applicationLogHandler, "ocr"))
	sharedScreenshotRuntimeRoot := filepath.Join(sharedRuntimeRoot, "screenshot_selector")
	screenshotTempRoot := paths.TempDir
	screenshotRelativeDir := "screenshots/inbox"
	if configured, ok := lolHexConfig["screenshot_dir"].(string); ok && configured != "" { screenshotRelativeDir = configured }
	hexScreenshotDir, err := lolhex.ResolveScreenshotDirectory(hexCacheDir, screenshotRelativeDir)
	if err != nil { log.Fatalf("initialize LOL Hex screenshot import directory: %v", err) }
	screenshotSelectorService, err := shared.NewScreenshotSelectorService(sharedScreenshotRuntimeRoot, pythonRuntimeRoot, hexScreenshotDir, screenshotTempRoot)
	if err != nil { log.Fatalf("initialize shared screenshot selector: %v", err) }
	screenshotSelectorService.SetLogger(applogging.NewModuleLogger(applicationLogHandler, "screenshot"))
	sharedServices, err := shared.NewManager(lcuService, ocrService, screenshotSelectorService)
	if err != nil {
		log.Fatalf("initialize shared game services: %v", err)
	}
	if err := sharedServices.SetServiceNames("LCU", "OCR", "截图选择器"); err != nil {
		log.Fatalf("configure shared game services: %v", err)
	}
	var lolHexService *lolhex.LOLHexService
	lolHexService, err = lolhex.NewLOLHexService(hexCacheDir, filepath.Join(paths.LocalDir, "lol_hex_display.json"), lcuService, ocrService, screenshotSelectorService)
	if err != nil {
		log.Printf("LOL Hex built-in module unavailable: %v", err)
	} else {
		lolhex.ConfigureLogger(lolHexService, applogging.NewModuleLogger(applicationLogHandler, "lolhex"))
	}
	// TFT source code stays under app/internal/tft. Its writable
	// runtime data uses the centralized module storage paths in every environment.
	tftPaths, pathErr := paths.ForModule("tft")
	if pathErr != nil { log.Fatalf("resolve TFT paths: %v", pathErr) }
	tftService := tft.NewTFTServiceWithConfigManager(tftConfig, tftPaths.CacheDir, lcuService, ocrService, configManager)
	tftService.SetScreenshotSelector(screenshotSelectorService)
	tft.ConfigureLogger(tftService, applogging.NewModuleLogger(applicationLogHandler, "tft"))
	if err := coreApp.Modules().Register("tft", tft.NewTFTModule(tftService, sharedServices)); err != nil {
		log.Fatalf("register TFT module: %v", err)
	}
	// Hex is a built-in, manually started module. Register it even when its
	// runtime resources are missing so the module manager can report a clear
	// startup error instead of silently hiding it from the module list.
	if err := coreApp.Modules().Register("lol-hex-display", lolhex.NewLOLHexModule(lolHexService, sharedServices)); err != nil {
		log.Fatalf("register LOL Hex module: %v", err)
	}
	bilibiliSettingsService := desktop.NewBilibiliSettingsService(configManager, bilibiliConfig, bilibiliAdapter, fanMedalChecker)
	desktop.ConfigureBilibiliSettingsServiceLogger(bilibiliSettingsService, applogging.NewModuleLogger(applicationLogHandler, "bilibili"))
	bilibiliAuthService := desktop.NewBilibiliAuthService(bilibiliAuth, platformManager)
	desktop.ConfigureBilibiliAuthServiceLogger(bilibiliAuthService, applogging.NewModuleLogger(applicationLogHandler, "bilibili"))
	gameServicesMonitorService := desktop.NewGameServicesMonitorService(sharedServices, lcuService, ocrService)
	assetHandler := application.AssetFileServerFS(assets)
	imageCache, cacheErr := imagecache.NewWithPolicies(filepath.Join(cacheDir, "media-images"), assetHandler, map[string]imagecache.URLPolicy{"bilibili":imagecache.BilibiliURLPolicy})
	if cacheErr != nil { log.Printf("initialize local media image cache: %v", cacheErr) } else { assetHandler = imageCache; platformService.SetMediaImageCache(imageCache); imageCache.RefreshStats() }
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
			log.Fatalf("configure scene development asset proxy: %v", parseErr)
		}
		sceneAssets = httputil.NewSingleHostReverseProxy(viteURL)
	}
	sceneAssets = desktop.WrapLive2DAssetHandler(live2dService, sceneAssets)
	sceneService, err := desktop.NewSceneService(configManager, bilibiliEvents, sceneAssets, musicService, videoQueueService, live2dService)
	if err != nil { log.Fatalf("initialize scene browser source service: %v", err) }
	desktop.ConfigureSceneServiceLogger(sceneService, applogging.NewModuleLogger(applicationLogHandler, "scene"))
	sceneService.SetRequestNoticeBroker(requestNoticeBroker)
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
			application.NewService(bilibiliSettingsService),
			application.NewService(appearanceService),
			application.NewService(danmakuDisplayService),
			application.NewService(sceneService),
			application.NewService(voiceService),
			application.NewService(interactionRuleService),
			application.NewService(musicService),
			application.NewService(musicLyricsWindowService),
			application.NewService(videoQueueService),
			application.NewService(live2dService),
			application.NewService(bilibiliWebViewService),
		},
	})

	wailsApp = app
	tft.AttachEventEmitter(tftService, func(name string, data any) {
		if mainWindow, ok := app.Window.GetByName("main-window"); ok { mainWindow.EmitEvent(name, data) }
	})
	desktop.AttachVideoQueueSnapshotEmitter(videoQueueService, func(snapshot desktop.VideoQueueSnapshot) {
		if mainWindow, ok := app.Window.GetByName("main-window"); ok {
			mainWindow.EmitEvent("video:queue-snapshot", snapshot)
		}
	})
	monitorService.AttachWebView2Monitoring(app)
	desktop.AttachHTMLAudioPlayback(musicService, app)
	platformService.SetApplication(app, appConfig.Appearance.Theme == "light")
	platformManager.SetSnapshotHandler(func(snapshot []platform.ConnectionSnapshot) {
		if mainWindow, ok := app.Window.GetByName("main-window"); ok {
			mainWindow.EmitEvent("platform:status", snapshot)
		}
	})
	desktop.AttachDanmakuDisplayApplication(danmakuDisplayService, app)
	desktop.AttachMusicLyricsWindowApplication(musicLyricsWindowService, app)
	desktop.AttachBilibiliWebViewApplication(bilibiliWebViewService, app)
	app.OnShutdown(func() {
		log.Printf("application shutdown started")
		danmakuDisplayService.CloseWindowForShutdown()
		if err := sceneService.Shutdown(); err != nil { log.Printf("stop scene browser source service: %v", err) }
		musicLyricsWindowService.CloseWindowForShutdown()
		videoQueueService.Close()
		bilibiliWebViewService.CloseWindowForShutdown()
		if err := musicService.Shutdown(); err != nil {
			log.Printf("stop music playback engine: %v", err)
		}
		if err := mediaCatalog.Close(); err != nil {
			log.Printf("flush local media resource catalog: %v", err)
		}
	})

	background := application.NewRGBA(18, 20, 27, 255)
	if appConfig.Appearance.Theme == "light" {
		background = application.NewRGBA(245, 247, 251, 255)
	}
	mainWindow := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: "main-window", Title: "My-LiveHub", Width: 1440, Height: 900,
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
		mainWindow.EmitEvent("monitor:webview2", monitorService.GetWebView2Instances())
		mainWindow.EmitEvent("monitor:game-services", gameServicesMonitorService.GetSnapshot())
	})
	logMainWindowState := func(reason string) {
		log.Printf("main-window diagnostic: event=%s visible=%t minimised=%t maximised=%t focused=%t",
			reason, mainWindow.IsVisible(), mainWindow.IsMinimised(), mainWindow.IsMaximised(), mainWindow.IsFocused())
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
	log.Printf("main-window diagnostic: created")
	// Restore auxiliary windows only after the main WebView runtime is ready.
	// Creating the transparent overlay before app.Run() can initialise its
	// WebView before the native event loop and break transparent composition.
	mainWindow.OnWindowEvent(events.Common.WindowRuntimeReady, func(_ *application.WindowEvent) {
		logMainWindowState("runtime_ready")
		if os.Getenv("MYLIVEHUB_MEMORY_DIAGNOSTICS_LYRICS_OVERLAY") == "1" {
			if err := musicLyricsWindowService.OpenWindow(); err != nil {
				log.Printf("open diagnostic desktop lyrics overlay: %v", err)
			}
		}
		if danmakuWindowConfig.OpenOnStartup {
			if err := danmakuDisplayService.OpenWindow(); err != nil {
				log.Printf("restore danmaku overlay window: %v", err)
			}
		}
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
		log.Printf("tray diagnostic: menu_action=show_main_window")
		showMainWindow("tray_menu_show")
	})
	trayMenu.Add("检查更新").OnClick(func(_ *application.Context) {
		log.Printf("tray diagnostic: menu_action=check_updates")
		trayCheckUpdatesPending.Store(true)
		showMainWindow("tray_menu_check_updates")
	})
	trayMenu.AddSeparator()
	trayMenu.Add("退出 My-LiveHub").OnClick(func(_ *application.Context) {
		log.Printf("tray diagnostic: menu_action=quit")
		app.Quit()
	})
	tray.SetMenu(trayMenu)
	tray.OnClick(func() {
		logMainWindowState("tray_click_before")
		log.Printf("tray diagnostic: click_received")
		if mainWindow.IsVisible() {
			log.Printf("tray diagnostic: action=hide")
			mainWindow.Hide()
			logMainWindowState("tray_click_after_hide")
			return
		}
		log.Printf("tray diagnostic: action=show_and_focus")
		showMainWindow("tray_click_restore")
	})
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
