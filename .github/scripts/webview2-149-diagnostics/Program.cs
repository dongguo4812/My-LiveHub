using Microsoft.Web.WebView2.Core;
using Microsoft.Web.WebView2.WinForms;
using System.Collections.Concurrent;
using System.Diagnostics;
using System.Net;
using System.Net.Sockets;
using System.Security.Cryptography.X509Certificates;
using System.Text;
using System.Text.Json;
using System.Windows.Forms;

internal static class Program
{
    [STAThread]
    private static void Main(string[] args)
    {
        ApplicationConfiguration.Initialize();
        var form = new DiagnosticsForm(args.Length > 0 ? args[0] : "");
        Application.Run(form);
        Environment.ExitCode = form.ExitCode;
    }
}

internal sealed class DiagnosticsForm : Form
{
    private readonly WebView2 _main = new() { Dock = DockStyle.Fill };
    private readonly WebView2 _overlay = new() { Dock = DockStyle.Fill };
    private readonly HttpMediaServer _server;
    public int ExitCode { get; private set; }

    public DiagnosticsForm(string workletPath)
    {
        Text = "My-LiveHub WebView2 149 diagnostics";
        Width = 1280;
        Height = 720;
        ShowInTaskbar = false;

        var split = new SplitContainer
        {
            Dock = DockStyle.Fill,
            Orientation = Orientation.Vertical,
            SplitterDistance = 820,
        };
        split.Panel1.Controls.Add(_main);
        split.Panel2.Controls.Add(_overlay);
        Controls.Add(split);

        _server = new HttpMediaServer(workletPath);
        Shown += async (_, _) => await RunDiagnosticsAsync();
    }

    private async Task RunDiagnosticsAsync()
    {
        try
        {
            var runtimeDirectory = Path.Combine(AppContext.BaseDirectory, "WebView2");
            var runtimeExecutable = Path.Combine(runtimeDirectory, "msedgewebview2.exe");
            if (!File.Exists(runtimeExecutable))
                throw new FileNotFoundException("Fixed WebView2 Runtime executable is missing", runtimeExecutable);

            var runtimeVersion = FileVersionInfo.GetVersionInfo(runtimeExecutable).FileVersion ?? "";
            if (!runtimeVersion.StartsWith("149.0.4022.62", StringComparison.Ordinal))
                throw new InvalidOperationException($"Expected WebView2 Runtime 149.0.4022.62, found {runtimeVersion}");

            using (var certificate = new X509Certificate2(X509Certificate.CreateFromSignedFile(runtimeExecutable)))
            {
                if (!certificate.Subject.Contains("Microsoft", StringComparison.OrdinalIgnoreCase))
                    throw new InvalidOperationException("Fixed Runtime executable is not signed by Microsoft: " + certificate.Subject);
            }

            await _server.StartAsync();
            var userDataFolder = Path.Combine(Path.GetTempPath(), "mylivehub-webview2-149-" + Guid.NewGuid().ToString("N"));
            var options = new CoreWebView2EnvironmentOptions("--autoplay-policy=no-user-gesture-required");
            var environment = await CoreWebView2Environment.CreateAsync(runtimeDirectory, userDataFolder, options);

            await _main.EnsureCoreWebView2Async(environment);
            await _overlay.EnsureCoreWebView2Async(environment);

            var mainNavigation = WaitForNavigationAsync(_main.CoreWebView2);
            var overlayNavigation = WaitForNavigationAsync(_overlay.CoreWebView2);
            _main.CoreWebView2.Navigate(_server.BaseUrl + "/main");
            _overlay.CoreWebView2.Navigate(_server.BaseUrl + "/overlay");
            await Task.WhenAll(mainNavigation, overlayNavigation);

            var mainFrameId = _main.CoreWebView2.FrameId;
            var overlayFrameId = _overlay.CoreWebView2.FrameId;
            var initialMappings = await GetFrameMappingsAsync(environment);
            var mainProcess = initialMappings.FirstOrDefault(item => item.FrameId == mainFrameId);
            var overlayProcess = initialMappings.FirstOrDefault(item => item.FrameId == overlayFrameId);
            if (mainProcess is null || overlayProcess is null)
                throw new InvalidOperationException("WebView2 process API did not map both top-level frames: "
                    + JsonSerializer.Serialize(new { mainFrameId, overlayFrameId, initialMappings }));

            var mediaProperties = new ConcurrentDictionary<string, ConcurrentDictionary<string, string>>();
            var mediaPlayers = new ConcurrentDictionary<string, int>();
            var propertiesReceiver = _main.CoreWebView2.GetDevToolsProtocolEventReceiver("Media.playerPropertiesChanged");
            var eventsReceiver = _main.CoreWebView2.GetDevToolsProtocolEventReceiver("Media.playerEventsAdded");

            EventHandler<CoreWebView2DevToolsProtocolEventReceivedEventArgs> propertiesHandler = (_, eventArgs) =>
            {
                using var document = JsonDocument.Parse(eventArgs.ParameterObjectAsJson);
                var root = document.RootElement;
                var playerId = root.GetProperty("playerId").GetString() ?? "";
                var properties = mediaProperties.GetOrAdd(playerId, _ => new ConcurrentDictionary<string, string>());
                if (!root.TryGetProperty("properties", out var values)) return;
                foreach (var item in values.EnumerateArray())
                {
                    var name = item.GetProperty("name").GetString() ?? "";
                    var value = item.GetProperty("value").ToString();
                    properties[name] = value;
                }
            };
            EventHandler<CoreWebView2DevToolsProtocolEventReceivedEventArgs> eventsHandler = (_, eventArgs) =>
            {
                using var document = JsonDocument.Parse(eventArgs.ParameterObjectAsJson);
                var root = document.RootElement;
                var playerId = root.GetProperty("playerId").GetString() ?? "";
                if (!mediaPlayers.ContainsKey(playerId)) mediaPlayers[playerId] = 0;
                if (!root.TryGetProperty("events", out var values)) return;
                foreach (var item in values.EnumerateArray())
                {
                    if (item.GetProperty("value").GetString()?.Contains("kWebMediaPlayerDestroyed", StringComparison.Ordinal) == true)
                        mediaPlayers.AddOrUpdate(playerId, 1, (_, current) => Math.Max(current, 1));
                }
            };
            propertiesReceiver.DevToolsProtocolEventReceived += propertiesHandler;
            eventsReceiver.DevToolsProtocolEventReceived += eventsHandler;
            await _main.CoreWebView2.CallDevToolsProtocolMethodAsync("Media.enable", "{}");

            await _main.CoreWebView2.ExecuteScriptAsync("window.__startDone = false; window.start().then(() => window.__startDone = true)");
            await WaitForJsConditionAsync(_main.CoreWebView2, "window.__startDone === true", "initial audio graph creation");
            await WaitForPlaybackAsync(_main.CoreWebView2);

            var memory0 = await CaptureMemoryDumpAsync(_main.CoreWebView2, mainProcess.ProcessId);
            await Task.Delay(TimeSpan.FromSeconds(15));
            var memory15 = await CaptureMemoryDumpAsync(_main.CoreWebView2, mainProcess.ProcessId);
            await Task.Delay(TimeSpan.FromSeconds(15));
            var memory30 = await CaptureMemoryDumpAsync(_main.CoreWebView2, mainProcess.ProcessId);
            await Task.Delay(TimeSpan.FromSeconds(15));
            var memory45 = await CaptureMemoryDumpAsync(_main.CoreWebView2, mainProcess.ProcessId);
            await Task.Delay(TimeSpan.FromSeconds(15));
            var memory60 = await CaptureMemoryDumpAsync(_main.CoreWebView2, mainProcess.ProcessId);
            await Task.Delay(TimeSpan.FromSeconds(15));
            var memory75 = await CaptureMemoryDumpAsync(_main.CoreWebView2, mainProcess.ProcessId);
            await Task.Delay(TimeSpan.FromSeconds(15));
            var memory90 = await CaptureMemoryDumpAsync(_main.CoreWebView2, mainProcess.ProcessId);

            // Isolate 100ms renderer allocations and cross-process WebView2
            // message serialization while the same media graph remains active.
            // This is a transport proxy, not the Wails private IPC implementation.
            await _main.CoreWebView2.CallDevToolsProtocolMethodAsync("HeapProfiler.collectGarbage", "{}");
            var pollingHeapBefore = await _main.CoreWebView2.CallDevToolsProtocolMethodAsync("Runtime.getHeapUsage", "{}");
            var pollingMemoryBefore = await CaptureMemoryDumpAsync(_main.CoreWebView2, mainProcess.ProcessId);
            await _main.CoreWebView2.ExecuteScriptAsync("window.startBridgePolling()");
            var pollingSamples = new List<object>();
            for (var elapsedSeconds = 15; elapsedSeconds <= 90; elapsedSeconds += 15)
            {
                await Task.Delay(TimeSpan.FromSeconds(15));
                await _main.CoreWebView2.CallDevToolsProtocolMethodAsync("HeapProfiler.collectGarbage", "{}");
                var heapJson = await _main.CoreWebView2.CallDevToolsProtocolMethodAsync("Runtime.getHeapUsage", "{}");
                using var heapDocument = JsonDocument.Parse(heapJson);
                var stateJson = await _main.CoreWebView2.ExecuteScriptAsync("JSON.stringify(window.getBridgePollState())");
                var state = JsonSerializer.Deserialize<JsonElement>(JsonSerializer.Deserialize<string>(stateJson) ?? "{}");
                var memory = await CaptureMemoryDumpAsync(_main.CoreWebView2, mainProcess.ProcessId);
                pollingSamples.Add(new
                {
                    elapsedSeconds,
                    jsHeapUsedBytes = heapDocument.RootElement.GetProperty("usedSize").GetInt64(),
                    jsHeapTotalBytes = heapDocument.RootElement.GetProperty("totalSize").GetInt64(),
                    bridge = state,
                    memory,
                });
            }
            await _main.CoreWebView2.ExecuteScriptAsync("window.stopBridgePolling().then(() => window.__bridgePollingStopped = true)");
            await WaitForJsConditionAsync(_main.CoreWebView2, "window.__bridgePollingStopped === true", "100ms WebView2 bridge proxy drain");
            for (var collection = 0; collection < 3; collection++)
            {
                await _main.CoreWebView2.CallDevToolsProtocolMethodAsync("HeapProfiler.collectGarbage", "{}");
                await Task.Delay(250);
            }
            var pollingHeapAfterStop = await _main.CoreWebView2.CallDevToolsProtocolMethodAsync("Runtime.getHeapUsage", "{}");
            var pollingMemoryAfterStop = await CaptureMemoryDumpAsync(_main.CoreWebView2, mainProcess.ProcessId);
            var pollingFinalStateJson = await _main.CoreWebView2.ExecuteScriptAsync("JSON.stringify(window.getBridgePollState())");
            var pollingFinalState = JsonSerializer.Deserialize<JsonElement>(JsonSerializer.Deserialize<string>(pollingFinalStateJson) ?? "{}");
            if (pollingFinalState.GetProperty("sent").GetInt32() < 500)
                throw new InvalidOperationException("100ms Wails HTTP proxy did not execute enough polling ticks: " + pollingFinalState);
            if (pollingFinalState.GetProperty("acknowledged").GetInt32() != pollingFinalState.GetProperty("sent").GetInt32()
                || _server.RuntimeRequestsReceived != pollingFinalState.GetProperty("sent").GetInt32())
                throw new InvalidOperationException("100ms Wails HTTP proxy request/response counts did not match: "
                    + JsonSerializer.Serialize(new { pollingFinalState, runtimeRequestsReceived = _server.RuntimeRequestsReceived }));
            if (pollingFinalState.GetProperty("pending").GetInt32() != 0)
                throw new InvalidOperationException("100ms WebView2 bridge proxy left requests pending after stop: " + pollingFinalState);
            if (pollingFinalState.GetProperty("failed").GetInt32() != 0)
                throw new InvalidOperationException("100ms WebView2 bridge proxy reported failed acknowledgements: " + pollingFinalState);

            // The test WAV must be longer than Chromium's default 25 MiB forward
            // pin region. Continue past that region to verify whether old media
            // blocks are evicted as the playback position advances.
            var longSoakSnapshots = new List<MemorySnapshot> { memory90 };
            for (var elapsedSeconds = 120; elapsedSeconds <= 360; elapsedSeconds += 30)
            {
                await Task.Delay(TimeSpan.FromSeconds(30));
                var snapshot = await CaptureMemoryDumpAsync(_main.CoreWebView2, mainProcess.ProcessId);
                if (snapshot.Players.Count != 1)
                    throw new InvalidOperationException($"Long playback soak at {elapsedSeconds}s: expected one active WebMediaPlayer, got {snapshot.Players.Count}");
                longSoakSnapshots.Add(snapshot);
            }

            var longSoakSamples = longSoakSnapshots.Select((snapshot, index) => new
            {
                elapsedSeconds = 90 + index * 30,
                dataSourceBytes = snapshot.Players.Sum(player => player.DataSourceBytes),
                processPrivateBytes = snapshot.ProcessPrivateBytes,
                processWorkingSetBytes = snapshot.ProcessWorkingSetBytes,
            }).ToArray();
            var firstLongSoak = longSoakSnapshots[0];
            var lastLongSoak = longSoakSnapshots[^1];
            var longSoakTrend = new
            {
                durationSeconds = 360,
                dataSourceBytesAtNinetySeconds = firstLongSoak.Players.Sum(player => player.DataSourceBytes),
                dataSourceBytesAtSixMinutes = lastLongSoak.Players.Sum(player => player.DataSourceBytes),
                dataSourceDeltaBytes = lastLongSoak.Players.Sum(player => player.DataSourceBytes)
                    - firstLongSoak.Players.Sum(player => player.DataSourceBytes),
                maxDataSourceBytes = longSoakSnapshots.Max(snapshot => snapshot.Players.Sum(player => player.DataSourceBytes)),
                privateBytesAtNinetySeconds = firstLongSoak.ProcessPrivateBytes,
                privateBytesAtSixMinutes = lastLongSoak.ProcessPrivateBytes,
                privateBytesDelta = lastLongSoak.ProcessPrivateBytes - firstLongSoak.ProcessPrivateBytes,
                samples = longSoakSamples,
            };

            var trackResults = new List<object>();
            var trackSnapshots = new List<MemorySnapshot>();
            for (var track = 2; track <= 50; track++)
            {
                await _main.CoreWebView2.ExecuteScriptAsync($"window.__nextTrackDone = 0; window.nextTrack({track}).then(() => window.__nextTrackDone = {track})");
                await WaitForJsConditionAsync(_main.CoreWebView2, $"window.__nextTrackDone === {track}", $"track {track} transition");
                await WaitForPlaybackAsync(_main.CoreWebView2);
                await Task.Delay(1500);
                for (var collection = 0; collection < 3; collection++)
                {
                    await _main.CoreWebView2.CallDevToolsProtocolMethodAsync("HeapProfiler.collectGarbage", "{}");
                    await Task.Delay(250);
                }
                var stateJson = await _main.CoreWebView2.ExecuteScriptAsync("JSON.stringify(window.getState())");
                var state = JsonSerializer.Deserialize<JsonElement>(JsonSerializer.Deserialize<string>(stateJson) ?? "{}");
                if (state.GetProperty("oldSourcesRetained").GetInt32() != 0)
                    throw new InvalidOperationException($"Track {track}: old MediaElementAudioSourceNode remained alive after context close: {state}");
                if (state.GetProperty("contextState").GetString() != "running")
                    throw new InvalidOperationException($"Track {track}: shared AudioContext was not running: {state}");
                var snapshot = await CaptureMemoryDumpAsync(_main.CoreWebView2, mainProcess.ProcessId);
                trackSnapshots.Add(snapshot);
                trackResults.Add(new { track, state, snapshot });
                if (snapshot.Players.Count != 1)
                    throw new InvalidOperationException($"Track {track}: expected one active WebMediaPlayer, got {snapshot.Players.Count}");
                foreach (var objectName in new[] { "AudioContext", "MediaElementAudioSourceNode", "HTMLAudioElement", "AudioWorkletNode" })
                {
                    if (snapshot.BlinkObjects.GetValueOrDefault(objectName) != 1)
                        throw new InvalidOperationException($"Track {track}: expected exactly one live {objectName}, got {snapshot.BlinkObjects.GetValueOrDefault(objectName)}");
                }
            }

            var firstTrackSnapshot = trackSnapshots[0];
            var lastTrackSnapshot = trackSnapshots[^1];
            var firstTrackRenderer = firstTrackSnapshot.RendererMemory.FirstOrDefault();
            var lastTrackRenderer = lastTrackSnapshot.RendererMemory.FirstOrDefault();
            var memoryTrend = new
            {
                tracksTested = trackSnapshots.Count + 1,
                privateBytesAtFirstTrack = firstTrackSnapshot.ProcessPrivateBytes,
                privateBytesAtLastTrack = lastTrackSnapshot.ProcessPrivateBytes,
                privateBytesDeltaAcrossTrackLoop = lastTrackSnapshot.ProcessPrivateBytes - firstTrackSnapshot.ProcessPrivateBytes,
                privateBytesDeltaFromThirtySecondBaseline = lastTrackSnapshot.ProcessPrivateBytes - memory30.ProcessPrivateBytes,
                privateBytesDeltaFromNinetySecondBaseline = lastTrackSnapshot.ProcessPrivateBytes - memory90.ProcessPrivateBytes,
                partitionAllocatedDeltaAcrossTrackLoop = (lastTrackRenderer?.PartitionAllocatedBytes ?? 0)
                    - (firstTrackRenderer?.PartitionAllocatedBytes ?? 0),
                partitionCommittedDeltaAcrossTrackLoop = (lastTrackRenderer?.PartitionCommittedBytes ?? 0)
                    - (firstTrackRenderer?.PartitionCommittedBytes ?? 0),
                minPrivateBytes = trackSnapshots.Min(snapshot => snapshot.ProcessPrivateBytes),
                maxPrivateBytes = trackSnapshots.Max(snapshot => snapshot.ProcessPrivateBytes),
            };

            // The production htmlAudio.ts keeps the same AudioContext running when
            // replacing a track. The preceding loop suspends before source changes;
            // this second loop deliberately mirrors production's no-suspend path.
            var noSuspendResults = new List<object>();
            var noSuspendSnapshots = new List<MemorySnapshot>();
            for (var track = 51; track <= 100; track++)
            {
                await _main.CoreWebView2.ExecuteScriptAsync($"window.__nextTrackDone = 0; window.nextTrackWithoutSuspend({track}).then(() => window.__nextTrackDone = {track})");
                await WaitForJsConditionAsync(_main.CoreWebView2, $"window.__nextTrackDone === {track}", $"no-suspend track {track} transition");
                await WaitForPlaybackAsync(_main.CoreWebView2);
                await Task.Delay(1500);
                for (var collection = 0; collection < 3; collection++)
                {
                    await _main.CoreWebView2.CallDevToolsProtocolMethodAsync("HeapProfiler.collectGarbage", "{}");
                    await Task.Delay(250);
                }
                var stateJson = await _main.CoreWebView2.ExecuteScriptAsync("JSON.stringify(window.getState())");
                var state = JsonSerializer.Deserialize<JsonElement>(JsonSerializer.Deserialize<string>(stateJson) ?? "{}");
                var snapshot = await CaptureMemoryDumpAsync(_main.CoreWebView2, mainProcess.ProcessId);
                noSuspendSnapshots.Add(snapshot);
                noSuspendResults.Add(new { track, state, snapshot });
                if (snapshot.Players.Count != 1)
                    throw new InvalidOperationException($"No-suspend track {track}: expected one active WebMediaPlayer, got {snapshot.Players.Count}");
                foreach (var objectName in new[] { "AudioContext", "MediaElementAudioSourceNode", "HTMLAudioElement", "AudioWorkletNode" })
                {
                    if (snapshot.BlinkObjects.GetValueOrDefault(objectName) != 1)
                        throw new InvalidOperationException($"No-suspend track {track}: expected exactly one live {objectName}, got {snapshot.BlinkObjects.GetValueOrDefault(objectName)}");
                }
            }

            var firstNoSuspendSnapshot = noSuspendSnapshots[0];
            var lastNoSuspendSnapshot = noSuspendSnapshots[^1];
            var firstNoSuspendRenderer = firstNoSuspendSnapshot.RendererMemory.FirstOrDefault();
            var lastNoSuspendRenderer = lastNoSuspendSnapshot.RendererMemory.FirstOrDefault();
            var memoryTrendWithoutSuspend = new
            {
                tracksTested = noSuspendSnapshots.Count,
                privateBytesAtFirstTrack = firstNoSuspendSnapshot.ProcessPrivateBytes,
                privateBytesAtLastTrack = lastNoSuspendSnapshot.ProcessPrivateBytes,
                privateBytesDeltaAcrossTrackLoop = lastNoSuspendSnapshot.ProcessPrivateBytes - firstNoSuspendSnapshot.ProcessPrivateBytes,
                partitionAllocatedDeltaAcrossTrackLoop = (lastNoSuspendRenderer?.PartitionAllocatedBytes ?? 0)
                    - (firstNoSuspendRenderer?.PartitionAllocatedBytes ?? 0),
                partitionCommittedDeltaAcrossTrackLoop = (lastNoSuspendRenderer?.PartitionCommittedBytes ?? 0)
                    - (firstNoSuspendRenderer?.PartitionCommittedBytes ?? 0),
                minPrivateBytes = noSuspendSnapshots.Min(snapshot => snapshot.ProcessPrivateBytes),
                maxPrivateBytes = noSuspendSnapshots.Max(snapshot => snapshot.ProcessPrivateBytes),
            };

            var mainPid = mainProcess.ProcessId;
            var activePlayer = memory30.Players.FirstOrDefault();
            if (activePlayer is null)
                throw new InvalidOperationException("WebView2 149 memory dump did not expose an active WebMediaPlayer");
            if (activePlayer.RendererPid != mainPid)
                throw new InvalidOperationException($"Media renderer PID {activePlayer.RendererPid} does not match main frame PID {mainPid}");

            // Match htmlAudio.ts stop exactly first: clear the media resource but
            // leave the reusable AudioContext running. Then suspend it separately
            // to see whether suspension is what actually releases WebMediaPlayer.
            await _main.CoreWebView2.ExecuteScriptAsync("window.__stopDone = false; window.stopPlaybackWithoutSuspend().then(() => window.__stopDone = true)");
            await WaitForJsConditionAsync(_main.CoreWebView2, "window.__stopDone === true", "production-style stop without context suspension");
            await Task.Delay(1500);
            for (var collection = 0; collection < 3; collection++)
            {
                await _main.CoreWebView2.CallDevToolsProtocolMethodAsync("HeapProfiler.collectGarbage", "{}");
                await Task.Delay(250);
            }
            var stoppedWithoutSuspendStateJson = await _main.CoreWebView2.ExecuteScriptAsync("JSON.stringify(window.getState())");
            var stoppedWithoutSuspendState = JsonSerializer.Deserialize<JsonElement>(JsonSerializer.Deserialize<string>(stoppedWithoutSuspendStateJson) ?? "{}");
            var stoppedWithoutSuspend = await CaptureMemoryDumpAsync(_main.CoreWebView2, mainProcess.ProcessId);

            await _main.CoreWebView2.ExecuteScriptAsync("window.__suspendDone = false; window.suspendPlaybackGraph().then(() => window.__suspendDone = true)");
            await WaitForJsConditionAsync(_main.CoreWebView2, "window.__suspendDone === true", "explicit AudioContext suspension after stop");
            await Task.Delay(1500);
            for (var collection = 0; collection < 3; collection++)
            {
                await _main.CoreWebView2.CallDevToolsProtocolMethodAsync("HeapProfiler.collectGarbage", "{}");
                await Task.Delay(250);
            }
            var stoppedStateJson = await _main.CoreWebView2.ExecuteScriptAsync("JSON.stringify(window.getState())");
            var stoppedState = JsonSerializer.Deserialize<JsonElement>(JsonSerializer.Deserialize<string>(stoppedStateJson) ?? "{}");
            if (stoppedState.GetProperty("oldSourcesRetained").GetInt32() != 0
                || stoppedState.GetProperty("oldContextsRetained").GetInt32() != 0
                || stoppedState.GetProperty("oldWorkletsRetained").GetInt32() != 0)
                throw new InvalidOperationException($"Stop retained old audio graph objects: {stoppedState}");
            var stopped = await CaptureMemoryDumpAsync(_main.CoreWebView2, mainProcess.ProcessId);
            await Task.Delay(TimeSpan.FromSeconds(30));
            var stopped30 = await CaptureMemoryDumpAsync(_main.CoreWebView2, mainProcess.ProcessId);
            await Task.Delay(TimeSpan.FromSeconds(30));
            var stopped60 = await CaptureMemoryDumpAsync(_main.CoreWebView2, mainProcess.ProcessId);
            foreach (var stoppedSnapshot in new[] { stopped, stopped30, stopped60 })
            {
                if (stoppedSnapshot.Players.Count != 0)
                    throw new InvalidOperationException("WebMediaPlayer memory allocations remained after stop: "
                        + JsonSerializer.Serialize(stoppedSnapshot.Players));
                foreach (var objectName in new[] { "AudioContext", "MediaElementAudioSourceNode", "HTMLAudioElement", "AudioWorkletNode" })
                {
                    if (stoppedSnapshot.BlinkObjects.GetValueOrDefault(objectName) != 1)
                        throw new InvalidOperationException($"Stopped renderer did not retain exactly one reusable {objectName}: "
                            + JsonSerializer.Serialize(stoppedSnapshot.BlinkObjects));
                }
            }
            if (stopped.BlinkObjects.GetValueOrDefault("AudioContext") != 1
                || stopped.BlinkObjects.GetValueOrDefault("MediaElementAudioSourceNode") != 1
                || stopped.BlinkObjects.GetValueOrDefault("HTMLAudioElement") != 1
                || stopped.BlinkObjects.GetValueOrDefault("AudioWorkletNode") != 1)
                throw new InvalidOperationException("Stop did not retain exactly one suspended reusable audio graph: "
                    + JsonSerializer.Serialize(stopped.BlinkObjects));

            var decoderSummary = mediaProperties.Values.Select(properties => new
            {
                decoder = properties.GetValueOrDefault("kAudioDecoderName", ""),
                codec = properties.GetValueOrDefault("kAudioCodecName", ""),
                platformDecoder = properties.GetValueOrDefault("kIsPlatformAudioDecoder", ""),
                renderer = properties.GetValueOrDefault("kRendererName", ""),
                frameUrl = properties.GetValueOrDefault("kFrameUrl", ""),
                frameTitle = properties.GetValueOrDefault("kFrameTitle", ""),
            }).ToArray();

            Console.WriteLine("WEBVIEW2_149_MEDIA_DIAGNOSTICS_PASS " + JsonSerializer.Serialize(new
            {
                runtimeVersion,
                mainFrameId,
                overlayFrameId,
                mainProcess,
                overlayProcess,
                memory0,
                memory15,
                memory30,
                memory45,
                memory60,
                memory75,
                memory90,
                pollingDiagnostics = new
                {
                    transport = "Wails v3.1 default HTTP fetch/JSON request-response proxy; Go MessageProcessor is measured separately",
                    durationSeconds = 90,
                    runtimeRequestsReceived = _server.RuntimeRequestsReceived,
                    heapBefore = pollingHeapBefore,
                    heapAfterStop = pollingHeapAfterStop,
                    memoryBefore = pollingMemoryBefore,
                    memoryAfterStop = pollingMemoryAfterStop,
                    samples = pollingSamples,
                    finalState = pollingFinalState,
                },
                longSoakTrend,
                trackResults,
                memoryTrend,
                noSuspendResults,
                memoryTrendWithoutSuspend,
                stoppedWithoutSuspend,
                stoppedWithoutSuspendState,
                stopped,
                stopped30,
                stopped60,
                decoderSummary,
                destroyedPlayers = mediaPlayers.Values.Sum(),
            }));

            propertiesReceiver.DevToolsProtocolEventReceived -= propertiesHandler;
            eventsReceiver.DevToolsProtocolEventReceived -= eventsHandler;
            ExitCode = 0;
        }
        catch (Exception exception)
        {
            Console.Error.WriteLine("WEBVIEW2_149_MEDIA_DIAGNOSTICS_FAIL " + exception);
            ExitCode = 1;
        }
        finally
        {
            _server.Dispose();
            BeginInvoke(Close);
        }
    }

    private static Task WaitForNavigationAsync(CoreWebView2 core)
    {
        var completion = new TaskCompletionSource(TaskCreationOptions.RunContinuationsAsynchronously);
        EventHandler<CoreWebView2NavigationCompletedEventArgs>? handler = null;
        handler = (_, eventArgs) =>
        {
            core.NavigationCompleted -= handler;
            if (eventArgs.IsSuccess) completion.TrySetResult();
            else completion.TrySetException(new InvalidOperationException("WebView2 navigation failed: " + eventArgs.WebErrorStatus));
        };
        core.NavigationCompleted += handler;
        return completion.Task.WaitAsync(TimeSpan.FromSeconds(30));
    }

    private static async Task WaitForJsConditionAsync(CoreWebView2 core, string expression, string description)
    {
        for (var attempt = 0; attempt < 80; attempt++)
        {
            var result = await core.ExecuteScriptAsync(expression);
            if (bool.TryParse(result, out var ready) && ready) return;
            await Task.Delay(250);
        }
        throw new TimeoutException($"WebView2 timed out waiting for {description}");
    }

    private static async Task WaitForPlaybackAsync(CoreWebView2 core)
    {
        for (var attempt = 0; attempt < 30; attempt++)
        {
            var json = await core.ExecuteScriptAsync("JSON.stringify(window.getState())");
            var state = JsonSerializer.Deserialize<JsonElement>(JsonSerializer.Deserialize<string>(json) ?? "{}");
            if (state.TryGetProperty("readyState", out var readyState)
                && readyState.GetInt32() >= 2
                && state.TryGetProperty("currentTime", out var currentTime)
                && currentTime.GetDouble() > 0)
                return;
            await Task.Delay(250);
        }
        throw new TimeoutException("WebView2 149 audio did not enter active playback");
    }

    private static async Task<List<FrameProcessMapping>> GetFrameMappingsAsync(CoreWebView2Environment environment)
    {
        var result = new List<FrameProcessMapping>();
        var processes = await environment.GetProcessExtendedInfosAsync();
        foreach (var process in processes)
        {
            if (process.ProcessInfo.Kind != CoreWebView2ProcessKind.Renderer) continue;
            foreach (var frame in process.AssociatedFrameInfos)
            {
                result.Add(new FrameProcessMapping(
                    frame.FrameId,
                    process.ProcessInfo.ProcessId,
                    frame.Source ?? "",
                    frame.Name ?? ""));
            }
        }
        return result;
    }

    private static async Task<MemorySnapshot> CaptureMemoryDumpAsync(CoreWebView2 core, int rendererPid)
    {
        var receiver = core.GetDevToolsProtocolEventReceiver("Tracing.tracingComplete");
        var completion = new TaskCompletionSource<string>(TaskCreationOptions.RunContinuationsAsynchronously);
        EventHandler<CoreWebView2DevToolsProtocolEventReceivedEventArgs> handler = (_, eventArgs) =>
            completion.TrySetResult(eventArgs.ParameterObjectAsJson);
        receiver.DevToolsProtocolEventReceived += handler;

        try
        {
            await core.CallDevToolsProtocolMethodAsync("Tracing.start", JsonSerializer.Serialize(new
            {
                categories = "disabled-by-default-memory-infra",
                transferMode = "ReturnAsStream",
            }));
            var requestJson = await core.CallDevToolsProtocolMethodAsync("Tracing.requestMemoryDump", JsonSerializer.Serialize(new
            {
                deterministic = true,
                levelOfDetail = "detailed",
            }));
            using (var request = JsonDocument.Parse(requestJson))
            {
                if (!request.RootElement.GetProperty("success").GetBoolean())
                    throw new InvalidOperationException("WebView2 149 memory dump request failed");
            }

            await core.CallDevToolsProtocolMethodAsync("Tracing.end", "{}");
            var completionJson = await completion.Task.WaitAsync(TimeSpan.FromSeconds(30));
            using var completionDocument = JsonDocument.Parse(completionJson);
            var streamHandle = completionDocument.RootElement.GetProperty("stream").GetString()
                ?? throw new InvalidOperationException("WebView2 149 tracing stream handle is missing");

            var trace = new StringBuilder();
            while (true)
            {
                var chunkJson = await core.CallDevToolsProtocolMethodAsync("IO.read", JsonSerializer.Serialize(new
                {
                    handle = streamHandle,
                    size = 4 * 1024 * 1024,
                }));
                using var chunk = JsonDocument.Parse(chunkJson);
                var data = chunk.RootElement.GetProperty("data").GetString() ?? "";
                if (chunk.RootElement.TryGetProperty("base64Encoded", out var base64) && base64.GetBoolean())
                    trace.Append(Encoding.UTF8.GetString(Convert.FromBase64String(data)));
                else
                    trace.Append(data);
                if (chunk.RootElement.GetProperty("eof").GetBoolean()) break;
            }

            try
            {
                await core.CallDevToolsProtocolMethodAsync("IO.close", JsonSerializer.Serialize(new { handle = streamHandle }));
            }
            catch { }

            using var traceDocument = JsonDocument.Parse(trace.ToString());
            var snapshot = ParseMemorySnapshot(traceDocument.RootElement, rendererPid);
            var processMemory = ReadProcessMemory(rendererPid);
            return snapshot with
            {
                ProcessPrivateBytes = processMemory.PrivateBytes,
                ProcessWorkingSetBytes = processMemory.WorkingSetBytes,
            };
        }
        finally
        {
            receiver.DevToolsProtocolEventReceived -= handler;
        }
    }

    private static MemorySnapshot ParseMemorySnapshot(JsonElement trace, int rendererPid)
    {
        var players = new List<PlayerMemory>();
        var rendererMemory = new List<RendererMemory>();
        var blinkObjects = new Dictionary<string, int>
        {
            ["AudioContext"] = 0,
            ["MediaElementAudioSourceNode"] = 0,
            ["HTMLAudioElement"] = 0,
            ["AudioWorkletNode"] = 0,
        };

        if (!trace.TryGetProperty("traceEvents", out var events)) return new MemorySnapshot(players, rendererMemory, blinkObjects);

        // A memory trace contains dumps from several WebView2 processes and may
        // contain more than one dump event for a renderer. Never sum object_count
        // across those events: doing so double-counts the same live Blink objects.
        // Select only the latest allocator dump for the main frame's renderer PID.
        var rendererDumps = events.EnumerateArray()
            .Where(item => item.TryGetProperty("pid", out var pidElement)
                && pidElement.GetInt32() == rendererPid
                && item.TryGetProperty("args", out var args)
                && args.TryGetProperty("dumps", out var dumps)
                && dumps.TryGetProperty("allocators", out _))
            .OrderByDescending(item => item.TryGetProperty("ts", out var timestamp)
                ? timestamp.GetDouble()
                : 0)
            .Take(1);

        foreach (var item in rendererDumps)
        {
            var args = item.GetProperty("args");
            var dumps = args.GetProperty("dumps");
            var allocators = dumps.GetProperty("allocators");
            var pid = rendererPid;
            var allocated = ReadHexSize(allocators, "partition_alloc/allocated_objects");
            var committed = ReadHexSize(allocators, "partition_alloc/partitions");
            if (allocated > 0 || committed > 0)
                rendererMemory.Add(new RendererMemory(pid, allocated, committed));

            foreach (var candidate in blinkObjects.Keys.ToArray())
            {
                foreach (var allocator in allocators.EnumerateObject())
                {
                    if (!allocator.Name.StartsWith($"blink_objects/blink_gc/main/{candidate} (", StringComparison.Ordinal))
                        continue;
                    if (allocator.Value.TryGetProperty("attrs", out var attrs)
                        && attrs.TryGetProperty("object_count", out var count)
                        && count.TryGetProperty("value", out var value)
                        && int.TryParse(value.GetString(), out var parsed))
                        blinkObjects[candidate] += parsed;
                }
            }

            foreach (var allocator in allocators.EnumerateObject())
            {
                var match = System.Text.RegularExpressions.Regex.Match(
                    allocator.Name,
                    @"^media/webmediaplayer/(player_0x[0-9a-f]+)$",
                    System.Text.RegularExpressions.RegexOptions.IgnoreCase);
                if (!match.Success) continue;
                var playerId = match.Groups[1].Value;
                var state = ReadString(allocator.Value, "player_state");
                var total = ReadHexSize(allocators, "media/webmediaplayer");
                var audio = ReadHexSize(allocators, $"media/webmediaplayer/audio/{playerId}");
                var dataSource = ReadHexSize(allocators, $"media/webmediaplayer/data_source/{playerId}");
                var demuxer = ReadHexSize(allocators, $"media/webmediaplayer/demuxer/{playerId}");
                players.Add(new PlayerMemory(pid, playerId, state, total, audio, dataSource, demuxer));
            }
        }

        return new MemorySnapshot(players, rendererMemory, blinkObjects);
    }

    private static (long PrivateBytes, long WorkingSetBytes) ReadProcessMemory(int processId)
    {
        try
        {
            using var process = Process.GetProcessById(processId);
            process.Refresh();
            return (process.PrivateMemorySize64, process.WorkingSet64);
        }
        catch (ArgumentException)
        {
            return (0, 0);
        }
        catch (InvalidOperationException)
        {
            return (0, 0);
        }
    }

    private static long ReadHexSize(JsonElement allocators, string name)
    {
        if (!allocators.TryGetProperty(name, out var dump)
            || !dump.TryGetProperty("attrs", out var attrs)
            || !attrs.TryGetProperty("size", out var size)
            || !size.TryGetProperty("value", out var value))
            return 0;
        var raw = value.GetString() ?? "";
        if (raw.StartsWith("0x", StringComparison.OrdinalIgnoreCase)) raw = raw[2..];
        return long.TryParse(raw, System.Globalization.NumberStyles.HexNumber, null, out var parsed) ? parsed : 0;
    }

    private static string ReadString(JsonElement dump, string attribute)
    {
        return dump.TryGetProperty("attrs", out var attrs)
            && attrs.TryGetProperty(attribute, out var value)
            && value.TryGetProperty("value", out var text)
            ? text.GetString() ?? ""
            : "";
    }
}

internal sealed class HttpMediaServer : IDisposable
{
    private readonly TcpListener _listener = new(IPAddress.Loopback, 0);
    private readonly CancellationTokenSource _cancellation = new();
    private readonly byte[] _audio;
    private readonly byte[] _worklet;
    private long _runtimeRequestsReceived;
    public string BaseUrl { get; private set; } = "";
    public long RuntimeRequestsReceived => Interlocked.Read(ref _runtimeRequestsReceived);

    public HttpMediaServer(string workletPath)
    {
        if (string.IsNullOrWhiteSpace(workletPath) || !File.Exists(workletPath))
            throw new FileNotFoundException("Project AudioWorklet source was not found", workletPath);
        _worklet = File.ReadAllBytes(workletPath);
        _audio = CreateWaveFile(seconds: 600, sampleRate: 48_000);
    }

    public Task StartAsync()
    {
        _listener.Start();
        var port = ((IPEndPoint)_listener.LocalEndpoint).Port;
        BaseUrl = $"http://127.0.0.1:{port}";
        _ = Task.Run(AcceptLoopAsync);
        return Task.CompletedTask;
    }

    private async Task AcceptLoopAsync()
    {
        while (!_cancellation.IsCancellationRequested)
        {
            try
            {
                var client = await _listener.AcceptTcpClientAsync(_cancellation.Token);
                _ = Task.Run(() => HandleClientAsync(client));
            }
            catch (OperationCanceledException) { break; }
            catch (ObjectDisposedException) { break; }
        }
    }

    private async Task HandleClientAsync(TcpClient client)
    {
        using (client)
        {
            try
            {
                var stream = client.GetStream();
                var headerBytes = new List<byte>();
                var one = new byte[1];
                while (headerBytes.Count < 32 * 1024)
                {
                    var read = await stream.ReadAsync(one);
                    if (read == 0) return;
                    headerBytes.Add(one[0]);
                    var count = headerBytes.Count;
                    if (count >= 4
                        && headerBytes[count - 4] == 13 && headerBytes[count - 3] == 10
                        && headerBytes[count - 2] == 13 && headerBytes[count - 1] == 10)
                        break;
                }

                var request = Encoding.ASCII.GetString(headerBytes.ToArray());
                var lines = request.Split("\r\n", StringSplitOptions.RemoveEmptyEntries);
                if (lines.Length == 0) return;
                var requestParts = lines[0].Split(' ');
                if (requestParts.Length < 2) return;
                var method = requestParts[0];
                var path = requestParts[1].Split('?')[0];
                var headers = new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase);
                foreach (var line in lines.Skip(1))
                {
                    var separator = line.IndexOf(':');
                    if (separator > 0) headers[line[..separator].Trim()] = line[(separator + 1)..].Trim();
                }

                if (path == "/wails/runtime" && method.Equals("POST", StringComparison.OrdinalIgnoreCase))
                {
                    if (!headers.TryGetValue("Content-Length", out var rawLength)
                        || !int.TryParse(rawLength, out var contentLength)
                        || contentLength < 1
                        || contentLength > 1024 * 1024)
                    {
                        await WriteResponseAsync(stream, method, 400, "Bad Request", "application/json; charset=utf-8", Encoding.UTF8.GetBytes("{\\"error\\":\\"invalid content length\\"}"), null);
                        return;
                    }

                    var body = new byte[contentLength];
                    await stream.ReadExactlyAsync(body);
                    using var requestJson = JsonDocument.Parse(body);
                    var root = requestJson.RootElement;
                    var callArgs = root.GetProperty("args");
                    var callId = callArgs.GetProperty("call-id").GetString();
                    if (root.GetProperty("object").GetInt32() != 0
                        || root.GetProperty("method").GetInt32() != 0
                        || string.IsNullOrWhiteSpace(callId))
                    {
                        await WriteResponseAsync(stream, method, 400, "Bad Request", "application/json; charset=utf-8", Encoding.UTF8.GetBytes("{\\"error\\":\\"invalid runtime call\\"}"), null);
                        return;
                    }

                    Interlocked.Increment(ref _runtimeRequestsReceived);
                    await WriteResponseAsync(stream, method, 200, "OK", "application/json; charset=utf-8", Encoding.UTF8.GetBytes("null"), null);
                    return;
                }

                if (path == "/audio.wav")
                {
                    await WriteAudioResponseAsync(stream, method, headers);
                    return;
                }

                if (path == "/worklet.js")
                {
                    await WriteResponseAsync(stream, method, 200, "OK", "text/javascript; charset=utf-8", _worklet, null);
                    return;
                }

                var html = path == "/overlay" ? OverlayHtml : MainHtml;
                await WriteResponseAsync(stream, method, 200, "OK", "text/html; charset=utf-8", Encoding.UTF8.GetBytes(html), null);
            }
            catch (IOException) { }
            catch (ObjectDisposedException) { }
        }
    }

    private async Task WriteAudioResponseAsync(NetworkStream stream, string method, Dictionary<string, string> headers)
    {
        var start = 0;
        var end = _audio.Length - 1;
        var partial = headers.TryGetValue("Range", out var range);
        if (partial)
        {
            var match = System.Text.RegularExpressions.Regex.Match(range!, @"bytes=(\d+)-(\d*)");
            if (match.Success)
            {
                start = int.Parse(match.Groups[1].Value);
                if (match.Groups[2].Success && match.Groups[2].Value.Length > 0)
                    end = Math.Min(end, int.Parse(match.Groups[2].Value));
            }
        }

        if (start < 0 || start >= _audio.Length || end < start)
        {
            var error = Encoding.ASCII.GetBytes("HTTP/1.1 416 Range Not Satisfiable\r\nContent-Range: bytes */" + _audio.Length + "\r\nConnection: close\r\n\r\n");
            await stream.WriteAsync(error);
            return;
        }

        var length = end - start + 1;
        var status = partial ? "206 Partial Content" : "200 OK";
        var response = new StringBuilder()
            .Append("HTTP/1.1 ").Append(status).Append("\r\n")
            .Append("Content-Type: audio/wav\r\n")
            .Append("Accept-Ranges: bytes\r\n")
            .Append("Cache-Control: no-store\r\n")
            .Append("Access-Control-Allow-Origin: *\r\n")
            .Append("Content-Length: ").Append(length).Append("\r\n");
        if (partial) response.Append("Content-Range: bytes ").Append(start).Append('-').Append(end).Append('/').Append(_audio.Length).Append("\r\n");
        response.Append("Connection: close\r\n\r\n");
        await stream.WriteAsync(Encoding.ASCII.GetBytes(response.ToString()));
        if (!method.Equals("HEAD", StringComparison.OrdinalIgnoreCase))
            await stream.WriteAsync(_audio.AsMemory(start, length));
    }

    private static async Task WriteResponseAsync(NetworkStream stream, string method, int statusCode, string status, string contentType, byte[] body, string? extraHeaders)
    {
        var header = new StringBuilder()
            .Append("HTTP/1.1 ").Append(statusCode).Append(' ').Append(status).Append("\r\n")
            .Append("Content-Type: ").Append(contentType).Append("\r\n")
            .Append("Cache-Control: no-store\r\n")
            .Append("Content-Length: ").Append(body.Length).Append("\r\n");
        if (!string.IsNullOrEmpty(extraHeaders)) header.Append(extraHeaders).Append("\r\n");
        header.Append("Connection: close\r\n\r\n");
        await stream.WriteAsync(Encoding.ASCII.GetBytes(header.ToString()));
        if (!method.Equals("HEAD", StringComparison.OrdinalIgnoreCase))
            await stream.WriteAsync(body);
    }

    private static byte[] CreateWaveFile(int seconds, int sampleRate)
    {
        const short channels = 1;
        const short bitsPerSample = 16;
        var dataLength = checked(seconds * sampleRate * channels * (bitsPerSample / 8));
        using var output = new MemoryStream(44 + dataLength);
        using var writer = new BinaryWriter(output);
        writer.Write(Encoding.ASCII.GetBytes("RIFF"));
        writer.Write(36 + dataLength);
        writer.Write(Encoding.ASCII.GetBytes("WAVE"));
        writer.Write(Encoding.ASCII.GetBytes("fmt "));
        writer.Write(16);
        writer.Write((short)1);
        writer.Write(channels);
        writer.Write(sampleRate);
        writer.Write(sampleRate * channels * (bitsPerSample / 8));
        writer.Write((short)(channels * (bitsPerSample / 8)));
        writer.Write(bitsPerSample);
        writer.Write(Encoding.ASCII.GetBytes("data"));
        writer.Write(dataLength);
        for (var index = 0; index < seconds * sampleRate; index++)
        {
            var sample = (short)(Math.Sin(index * 2 * Math.PI * 440 / sampleRate) * 5000);
            writer.Write(sample);
        }
        writer.Flush();
        return output.ToArray();
    }

    private const string MainHtml = """
<!doctype html>
<html>
<head><meta charset="utf-8"><title>My-LiveHub Main Window</title></head>
<body>
<script>
window.name = 'main-window';
window.__oldSourceRefs = [];
window.__oldContextRefs = [];
window.__oldWorkletRefs = [];
window.__lastContextClosed = false;
window.__lastWorkletPortClosed = false;
window.__bridgePoll = { timer: 0, sent: 0, acknowledged: 0, failed: 0, nextId: 0, pendingResolvers: new Map() };
window.getBridgePollState = function () {
  const state = window.__bridgePoll;
  return { sent: state.sent, acknowledged: state.acknowledged, failed: state.failed, pending: state.pendingResolvers.size };
};
window.startBridgePolling = function () {
  const state = window.__bridgePoll;
  state.timer = setInterval(() => {
    const audio = window.__audio;
    if (!audio || audio.paused || audio.ended || state.pendingResolvers.size > 0) return;
    const id = String(++state.nextId);
    const payload = {
      object: 0,
      method: 0,
      args: {
        'call-id': id,
        methodName: 'github.com/dongguo4812/My-LiveHub/app/internal/desktop.MusicService.ReportHTMLAudioEvent',
        args: [1, 'timeupdate', Math.round(audio.currentTime * 1000), Math.round((audio.duration || 0) * 1000), ''],
      },
    };
    state.sent++;
    const pending = new Promise((resolve, reject) => state.pendingResolvers.set(id, { resolve, reject }));
    void fetch(window.location.origin + '/wails/runtime', {
      method: 'POST',
      headers: {
        'x-wails-client-id': 'renderer-memory-diagnostic',
        'Content-Type': 'application/json',
      },
      body: JSON.stringify(payload),
    }).then(response => {
      if (!response.ok) throw new Error('Wails runtime proxy HTTP ' + response.status);
      return response.json();
    }).then(result => {
      const resolvers = state.pendingResolvers.get(id);
      if (!resolvers) return;
      state.pendingResolvers.delete(id);
      state.acknowledged++;
      resolvers.resolve(result);
    }).catch(error => {
      const resolvers = state.pendingResolvers.get(id);
      if (!resolvers) return;
      state.pendingResolvers.delete(id);
      state.failed++;
      resolvers.reject(error);
    });
    void pending.catch(() => {});
  }, 100);
};
window.stopBridgePolling = async function () {
  const state = window.__bridgePoll;
  clearInterval(state.timer);
  const deadline = Date.now() + 5000;
  while (state.pendingResolvers.size > 0 && Date.now() < deadline) {
    await new Promise(resolve => setTimeout(resolve, 25));
  }
  return window.getBridgePollState();
};
window.start = async function () {
  const context = new AudioContext({ latencyHint: 'playback' });
  await context.audioWorklet.addModule('/worklet.js');
  const normalizer = new AudioWorkletNode(context, 'mylivehub-loudness-normalizer', {
    numberOfInputs: 1,
    numberOfOutputs: 1,
    channelCount: 2,
    channelCountMode: 'explicit',
    outputChannelCount: [2],
  });
  const gain = context.createGain();
  gain.gain.value = 0.8;
  const audio = new Audio('/audio.wav?track=1');
  audio.preload = 'none';
  const source = context.createMediaElementSource(audio);
  source.connect(normalizer).connect(gain).connect(context.destination);
  await context.resume();
  await audio.play();
  window.__context = context;
  window.__normalizer = normalizer;
  window.__gain = gain;
  window.__audio = audio;
  window.__source = source;
};
window.disposeWorklet = async function (node) {
  const port = node.port;
  let timeoutId;
  let handler;
  const acknowledgement = new Promise(resolve => {
    handler = event => {
      if (event.data?.type === 'disposed') resolve(true);
    };
    port.addEventListener('message', handler);
    port.start();
    port.postMessage({ type: 'dispose' });
  });
  const acknowledged = await Promise.race([
    acknowledgement,
    new Promise(resolve => { timeoutId = setTimeout(() => resolve(false), 1000); }),
  ]);
  if (timeoutId) clearTimeout(timeoutId);
  if (handler) port.removeEventListener('message', handler);
  port.close();
  return { acknowledged, portClosed: true };
};
window.nextTrack = async function (track) {
  const context = window.__context;
  const audio = window.__audio;
  audio.pause();
  audio.removeAttribute('src');
  audio.load();
  if (context.state === 'running') await context.suspend();
  audio.src = '/audio.wav?track=' + track;
  audio.load();
  await context.resume();
  await audio.play();
};
window.nextTrackWithoutSuspend = async function (track) {
  const audio = window.__audio;
  audio.pause();
  audio.removeAttribute('src');
  audio.load();
  audio.src = '/audio.wav?track=' + track;
  audio.load();
  await audio.play();
};
window.getState = function () {
  return {
    currentTime: window.__audio?.currentTime ?? 0,
    readyState: window.__audio?.readyState ?? 0,
    paused: window.__audio?.paused ?? true,
    oldSourcesRetained: window.__oldSourceRefs.filter(ref => ref.deref()).length,
    oldContextsRetained: window.__oldContextRefs.filter(ref => ref.deref()).length,
    oldWorkletsRetained: window.__oldWorkletRefs.filter(ref => ref.deref()).length,
    contextState: window.__context?.state ?? 'missing',
    lastDisposeAcknowledged: window.__lastDisposeAcknowledged ?? null,
    lastContextClosed: window.__lastContextClosed,
    lastWorkletPortClosed: window.__lastWorkletPortClosed,
    lastStopDisposeAcknowledged: window.__lastStopDisposeAcknowledged ?? null,
  };
};
window.stopPlayback = async function () {
  const context = window.__context;
  const audio = window.__audio;
  audio.pause();
  audio.removeAttribute('src');
  audio.load();
  if (context.state === 'running') await context.suspend();
};
window.stopPlaybackWithoutSuspend = async function () {
  const audio = window.__audio;
  audio.pause();
  audio.removeAttribute('src');
  audio.load();
};
window.suspendPlaybackGraph = async function () {
  const context = window.__context;
  if (context.state === 'running') await context.suspend();
};
</script>
</body>
</html>
""";

    private const string OverlayHtml = """
<!doctype html>
<html>
<head><meta charset="utf-8"><title>My-LiveHub Lyrics Overlay</title></head>
<body><script>window.name = 'music-lyrics-overlay';</script>Lyrics overlay diagnostics</body>
</html>
""";

    public void Dispose()
    {
        _cancellation.Cancel();
        _listener.Stop();
        _cancellation.Dispose();
    }
}

internal sealed record FrameProcessMapping(uint FrameId, int ProcessId, string Source, string Name);
internal sealed record PlayerMemory(int RendererPid, string PlayerId, string State, long TotalBytes, long AudioBytes, long DataSourceBytes, long DemuxerBytes);
internal sealed record RendererMemory(int ProcessId, long PartitionAllocatedBytes, long PartitionCommittedBytes);
internal sealed record MemorySnapshot(List<PlayerMemory> Players, List<RendererMemory> RendererMemory, Dictionary<string, int> BlinkObjects, long ProcessPrivateBytes = 0, long ProcessWorkingSetBytes = 0);
